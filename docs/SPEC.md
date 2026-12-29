# Language & Compiler Specification — Kuda (`δ&`, `.kd`)

> **Toolchain note (`v0.16.0+`):** As of `v0.16.0`, the compiler on `main` is 100% pure Kuda (`kudac/standalone/` and `kudac/`), with zero `.go` files. Historical `frontend/*.go`, `ir/*.go`, `verify/*.go`, and `grammar/grammar.go` citations in this specification refer to the archived Stage-0 Go implementation at git tag `bootstrap-go-archive` (`v0.15.1`).

> **Identity**: **Kuda** (`δ&` — *Delta Andromedae* in the M31 constellation), built with the `kuda` CLI over `.kd` source files — honoring Bell Labs / Lucent Technologies' Plan 9, Phil Winterbottom's **Alef** & **`acid`**, Inferno's **Limbo**, and Ken Thompson's **`8c`/`8a`** (see [`WHY_KUDA.md`](WHY_KUDA.md)).

This document is the authoritative specification for the `.kd` surface grammar (`grammar/kuda.bin`: `32,572 B` GTSV3 blob, `1,343` states, `359` symbols, `GLR=0`, `0` external scanner tokens; clean-break Swift/Go surface introduced in `v0.10.0`, current toolchain **`v0.17.0`**, with Go-style capitalization visibility, Swift `"""..."""` multi-line strings, Go grouped `import/const/var/let (...)`, and Go-style ASI), static type and Plan 9 capability system, build receipts, embedded pure-Kuda modules (`stdlib/`, `x/`), `.kdm` markup ([`KUDA_MARKUP.md`](KUDA_MARKUP.md)), permanent boundary invariants ([`ARCHITECTURE_INVARIANTS.md`](ARCHITECTURE_INVARIANTS.md), `KD7001`–`KD7004`), and six compilation targets (`bin`, `native`, `gopkg`, `wasm32`, `js`, `ptx`). External module dependencies resolve directly from published releases (`github.com/odvcencio/gotreesitter v1.0.0-rc.4`, `github.com/odvcencio/cells v0.5.0`, and `m31labs.dev/mdpp v0.6.3`).

---

## 1. Six Core Invariants

1. **Namespaces Are Capabilities & Dependency Injection (`uses`)**: Functions possess zero ambient authority. Every external effect — filesystem (`/fs`), network (`/net`, `/cap/net`), monotonic/wall clock (`/clock`), browser DOM (`/dom`, `/nav`), GPU buffers/passes (`/gpu`), or secrets (`/secrets`) — is declared as a Plan 9 mount row on `uses` and wired lexically via `rfork`, `mount`, and `bind`.
2. **Zero GC, Zero `'a` Lifetime Sigils**: Memory management combines pure `Copy` values, linear move-only handles (`Fid`, `Arena`, `chan<T>`), lexical scoped bump allocators (`arena name(64KiB) { ... }`), 32-bit typed slab indices (`Idx<T>`), and second-class borrowed views (`&T`, `&mut T`, `[]T`, `[]mut T`, `str`). No tracing garbage collector exists, and no lifetime parameter ever appears in a type signature.
3. **Wire Truth Is Type Truth (`@wire`, `@repr(c)`)**: Binary headers (`CELLBIN\x01`, `GSXM`, `9P2000.L`, IBM `COMP-3` financial records, WebGPU uniform blocks) declare explicit endianness (`u16le`..`u64be`) and compile-time verified byte sizes (`@wire(size=N, align=A)`).
4. **Canonical `GLR=0` Syntax & Pure Compilation**: `grammar/grammar.go` compiles with zero LR shift/reduce or reduce/reduce conflicts (`GLR=0`). `kuda fmt` takes zero configuration flags. Parsing, checking, formatting, and `kuda explain` never execute arbitrary user code.
5. **Sealed Build & Optimizer Receipts (`.kdreceipt.json`)**: Every compile merges AST/MIR capability rows, exact `@wire` field offset tables, two-tier `SigDigest`/`BodyDigest` Merkle hashes, `VerificationLedger` proof counts ([`VERIFICATION.md`](VERIFICATION.md)), and `ftlc --facts` machine-code proofs (`allocates`, `syscall`, `may_throw`, `code_bytes`, `frame_bytes`, `spill_slots`, `loops.vectorized`), gated statically via `@assert_fact(...)`.
6. **Penalty-Free `CGO_ENABLED=0` Go Interop (`--target=gopkg`)**: Because Go's `cmd/asm` *is* a Plan 9 assembler, `--target=gopkg` emits dependency-free `CGO_ENABLED=0` Go packages pairing `NOSPLIT` Plan 9 `.s` (`ftlc -O3` AVX2/NEON machine code, `~1.2–1.5 ns` call cost, `0 allocs/op`) with an auto-lowered pure-Go MIR twin for 100% `go test -race` ThreadSanitizer visibility and universal cross-compilation.

---

## 2. Lexical & `GLR=0` Surface Grammar (`grammar/`)

### 2.1 Lexical Elements

The last statement in a block may end at its closing brace, including
`func Note() -> Voice { return Voice.{note: 60} }`. In a value block,
an expression without an explicit `return` can supply the result.
`func Note() -> Voice { Voice.{note: 60} }` has the same result even
if the closing brace is on the next line.

- **Comments**: Line `// ...` and non-nested block `/* ... */` (preserved as visible `comment` nodes in the CST for `kuda fmt` and `taproot/lsp`).
- **Integer Literals**: Decimal (`4096`, `16_384`), hexadecimal (`0x4d58_5347`), and binary (`0b1010_0101`), with optional scalar type suffixes (`u8..u64`, `usize`, `i8..i64`, `isize`). Floating-point literals (`1.5`, `1.0e-6f32`) accept optional `f32`/`f64` suffixes.
- **Physical Unit Literals (`ir.TypeDuration`, `ir.TypeBytes`, `ir.TypeMoney`)**:
  - `Duration` (`i64` nanoseconds): `ns`, `us`, `ms`, `s`, `m`, `h` (e.g. `500ns`, `10ms`, `250ms`).
  - `Bytes` (`u64` exact bytes): binary `KiB`, `MiB`, `GiB` (`1024`-base), decimal `KB`, `MB`, `GB` (`1000`-base), and `B` (e.g. `4KiB`, `64KiB`, `32MiB`, `26KB`).
  - `Money` (`i64` micro-USD, `$1.00 == 1_000_000`, zero IEEE-754 drift): e.g. `$2.00`, `$0.000500`.
- **String, Multi-Line String, Byte, Interpolation & Struct Literals / Intrinsics**:
  - UTF-8 `"..."` (`str`) and Swift-style `"""\n...\n"""` multi-line string literals (closing-quote dedent, embedded `"`/`""` allowed, blank lines preserved) with compile-time zero-alloc `{expr}` interpolation inside `println`/`eprintln` (`println("{path}: {lines} lines, {data.len} bytes")`; `{{`/`}}` escapes braces; `{expr:format}` with `[[fill]align][#][0][width][.precision][type]`, for example `{n:#06x}`, `{name:<10}`, `{load:.2}`), plus byte literals `b"CELLBIN\x01"` / `@bytes("...")`.
  - Struct literals use unambiguous `GLR=0` `.{` syntax: `GsxmHeader.{ opcode: 3, request_id: req_id, payload_size: n }` and `pkg.Type.{ ... }`.
  - Enum variants use unified dot paths (`Status.Ready`) or contextual shorthand (`.Ready`) in both expressions and `match` patterns.
  - Layout & address intrinsics: `@sizeof(T)`, `@offsetof(T, field)`, and `@at(T, addr)`.
- **Go-Style Automatic Semicolon Insertion (`frontend/asi.go`)**:
  - Statements terminate cleanly on newlines when outside `()`/`[]` and non-statement brace blocks (`struct`, `enum`, `cap`, `match`, `alt`, `.{`). Multiline chained calls (`x\n  .trim()\n  .contains("a")`) and binary operators continue across lines without backslashes.
  - Single-line statement blocks may still separate statements with `;`.
- **Clean-Break Variable Declarations (`let` vs `var`)**:
  - `let` declares an immutable binding; `var` declares a mutable binding (sole variable keywords).
  - Both `let x: T` and `var x: T` auto-zero-initialize scalars, structs, and `[N]T` arrays (no `= 0` or `= null` boilerplate; `= null` on non-nullable arrays is rejected with `KD2004`). `mut` remains strictly for borrowed views (`&mut T`, `[]mut T`, `*mut T`) and mutable slice parameters (`mut xs: []mut i64`).
- **Executable Scripting & Cooperative Fibers**:
  - Shebang headers (`#!/usr/bin/env -S kuda run`) run `.kd` files directly via `kuda run` (see `examples/wc_script.kd`).
  - `--runtime=fibers` selects the uncolored 10k-fiber cooperative scheduler on freestanding targets.
- **Unused Import Hygiene (`KD2050`)**:
  - Every `import` must be referenced in the file (or explicitly ignored with `_`), or the checker emits `KD2050`.

### 2.2 Canonical Grammar Summary (`grammar/grammar.go`)

```ebnf
source_file     = { pkg_decl | import_decl | annotated_item } ;
pkg_decl        = ( "pkg" | "module" ) dot_path [ ";" ] ;
import_decl     = "import" ( "(" { import_spec } ")" | import_spec ) [ ";" ] ;
import_spec     = ( string_lit | import_dot_path ) [ "as" ident ] [ ";" ] ;
import_dot_path = ident { "." ident } [ "." "{" ident { "," ident } [ "," ] "}" ] ;

annotated_item  = { attribute }
                  ( fn_decl | struct_decl | enum_decl | cap_decl | const_decl
                  | global_decl | type_alias_decl | extern_decl | verify_decl | test_decl | bench_decl ) ;
attribute       = "@" ident [ "(" [ attr_arg { "," attr_arg } [ "," ] ] ")" ] ;
attr_arg        = ident ( "=" | "==" | "!=" | "<=" | "<" | ">=" | ">" ) ( ident | literal | cap_path )
                | ident | literal | cap_path ;

fn_decl         = "func" [ "(" param ")" ] ident [ type_params ] param_list [ "->" type | "!" ] [ uses_clause ] ( block | ";" ) ;
uses_clause     = "uses" uses_entry { "," uses_entry } ;
uses_entry      = cap_path [ ":" ( "ro" | "wo" | "rw" | "ctl" | "stat" | "none" ) ] ;

cap_decl        = "cap" ident [ "at" string_lit ] "{" { cap_entry [ "," | ";" ] } "}" ;
cap_entry       = ( "file" | "dir" ) ( string_lit | ident ) ":" [ cap_mode ] type ;

struct_decl     = [ "@soa" ] "struct" ident [ type_params ] "{" { field_decl [ "," ] } "}" ;
field_decl      = { attribute } ident ":" type [ "=" non_block_expr ] ;

const_decl      = "const" ( "(" { const_spec } ")" | const_spec ) [ ";" ] ;
const_spec      = ident [ ":" type ] "=" expr [ ";" ] ;
global_decl     = "var" ( "(" { var_spec } ")" | var_spec ) [ ";" ] ;
var_spec        = ident ( ":" type [ "=" expr ] | "=" expr ) [ ";" ] ;

func_type       = "func" "(" [ func_param { "," func_param } [ "," ] ] ")" [ "->" type ] ;
func_param      = [ ident ":" ] [ "mut" ] type ;

enum_decl       = "enum" ident [ type_params ] [ ":" primitive_type ] "{" { enum_variant [ "," ] } "}" ;
enum_variant    = { attribute } ident [ "(" int_lit ")" | "(" type_list ")" | "{" { field_decl [ "," ] } "}" | "=" non_block_expr ] ;

verify_decl     = "verify" ( string_lit | ident ) [ param_list ] [ uses_clause ] block ;
test_decl       = "test"   ( string_lit | ident ) [ uses_clause ] block ;
bench_decl      = "bench" string_lit [ "(" ident ":" "&" "mut" "Bench" ")" ] [ uses_clause ] block ;

block           = "{" { stmt } [ non_block_expr ] "}" ;
stmt            = let_stmt | var_stmt | guard_stmt | return_stmt | fail_stmt | defer_stmt | errdefer_stmt
                | arena_stmt | rfork_stmt | mount_stmt | bind_stmt
                | while_stmt | for_stmt | par_for_stmt | alt_stmt | break_stmt | continue_stmt
                | if_expr | match_expr | par_expr | block | assign_stmt | send_stmt | expr_stmt ;
let_stmt        = "let" ( "(" { var_spec } ")" | var_spec ) [ ";" ] ;
var_stmt        = "var" ( "(" { var_spec } ")" | var_spec ) [ ";" ] ;
defer_stmt      = "defer" ( block | non_block_expr ";" ) ;
errdefer_stmt   = "errdefer" ( block | non_block_expr ";" ) ;
guard_stmt      = "guard" expr "else" block ;
for_stmt        = [ "par" ] "for" [ ident "," ] ident "in" expr block ;
```

`func` and unified `.` are the sole canonical forms (zero legacy aliases). `func main()` (void, exits `0`) and `func main() !` (`!void`, supports `?` propagation, exits `0`/`1`) are both supported. `@soa struct` enables Struct-of-Arrays memory layout for cache-friendly vector loops.

In a fallible function, use `errdefer cleanup()` or `errdefer { cleanup() }` for cleanup on error. Each block runs its active cleanup handlers in reverse registration order. On `fail`, a failed `?`, or a returned result with a nonzero error tag, both `defer` and `errdefer` run. On success or normal block exit, only `defer` runs. Leaving a block removes its handlers. An infallible function rejects `errdefer` with `KD3205`.

Each loop iteration has its own cleanup scope. `continue` runs the active
`defer` handlers for that iteration, including any nested blocks it leaves.
`break` does the same before leaving the innermost loop. Neither exit runs
`errdefer` or drains the surrounding function's cleanup handlers. A return
expression is evaluated before its cleanup handlers run.

`match` evaluates its input once, even when a guard fails or an arm binds
payload fields. A `break` inside an arm exits the enclosing loop.

Calls evaluate the receiver first, then the arguments from left to right.
In `pair(level, update())`, the first argument receives the value of
`level` before `update()` runs. A slice argument still borrows its backing
array. Record fields, array elements and slice bounds also evaluate in
source order. The right operand of `&&` or `||` runs only when needed.
The same applies to the fallback in `value ?? fallback()` and
`value.unwrap_or(fallback())`. A range loop evaluates its bounds once,
from left to right. A `while` loop repeats its whole condition after
each iteration, including after `continue`.

A fixed array passes and returns by value. A function may change its own
`mut` parameter without changing the caller's array. A return captures
the elements before deferred code runs. You can index a call directly,
as in `Rows(matrix)[1][2]`. You can also use a view of a temporary
array within its scope, as in `let view = Pair()[1..]`. Returning a
slice into a local or a temporary array is an error (`KD3002`).

For an exported C23 function such as
`@export("Rows") func Rows(mut m: [2][3]i32) -> [2][3]i32`, pass a
two-dimensional C array. Store the result with
`struct kd_return_Rows result = Rows(matrix);` and read
`result.items[1][2]`. Python callers set the function's `ctypes`
`restype` to the generated `kd_return_Rows` class. Each result owns its
elements across later calls. Regenerate older bindings that declare a
pointer result for fixed arrays and rebuild the caller and library together.

Use `for item in collection` or `for index, item in collection` on a
record or enum with a method such as `func (s: &Shelf<T>) Items() -> []T`.
The receiver must be a shared reference. The method takes no additional
arguments and returns a read-only slice. The loop evaluates the receiver
and calls `Items()` once before the first iteration, even for an empty
slice. The usual lifetime, capability and parallel access checks apply
as for `for item in collection.Items()`. Arrays, slices, strings and
ranges keep their built-in iteration rules.

#### Function types and closures

`func(T, U) -> R` is the type of a function. Its value is the address of a
function: the name of a function, or a closure that names no local variable. It
can stand in each place where a type can, also in a tuple and in the data of an
enum. `&func(T, U) -> R` is a borrowed
function. It also holds a closure with the values that it captured, and can
stand only in a parameter, a `let` and a capture (`KD3302`).

A `uses` row belongs to a function type only in a parameter, in a field, in a
variable with a type, and in a `type` alias. In a parameter and in a field the
row has one entry. A tuple and the parentheses of an enum variant take an alias. In `func F() -> func(i64) uses /io/stdout:wo` the row belongs
to `F`. `func(T) -> R ! E` is a function that can fail with `E`.

A function converts to a function type if the parameters, their `mut` and the
result are the same (`KD2015`), and if the rights of the function are in the row
of the type (`KD4201`). A call through a value needs the row of the type. A
function type starts unset. A call of an unset value stops the program with
status 70.

A closure `|x: T| expression` or `|x: T| { ... }` copies the variables that it
names, at the place where it is written. It cannot change a copy (`KD3005`),
return a reference to one (`KD3002`), or capture a linear value (`KD3303`). A
closure with captures cannot be returned (`KD3302`) or stored (`KD2015`).

A linear or an optional result of a call through a value has the rules of a call
by name (`KD3101`, `KD2017`). A `@constant_time` function cannot make or reach
such a call (`KD4401`).

### 2.3 Operator Precedence (Lowest `1` to Highest `13`)

| Prec | Category | Operators | Associativity |
|---:|---|---|---|
| `1` | Logical OR | `\|\|` | Left |
| `2` | Logical AND | `&&` | Left |
| `3` | Bitwise OR | `\|` | Left |
| `4` | Bitwise XOR | `^` | Left |
| `5` | Bitwise AND | `&` | Left |
| `6` | Equality | `==`, `!=` | Left |
| `7` | Relational | `<`, `<=`, `>`, `>=` | Left |
| `8` | Bitwise Shift | `<<`, `>>` | Left |
| `9` | Additive | `+`, `-` | Left |
| `10` | Multiplicative | `*`, `/`, `%` | Left |
| `11` | Explicit Cast | `expr as Type` | Left |
| `12` | Prefix Unary / Receive | `-`, `!`, `~`, `*`, `&`, `&mut`, `<-ch` | Prefix |
| `13` | Postfix Try / Call / Access | `expr?`, `expr ?? fallback`, `f(...)`, `a[i]`, `a[lo..hi]`, `x.field`, `T.{...}` | Left |

Equality and relational operators bind tighter than `&`, `^` and `|`, as in C.
So `a & b == 0` is `a & (b == 0)`. Rule 9 of [section 3.5](#35-no-silent-zero)
refuses it when `a` is a number.

`<`, `<=`, `>` and `>=` on two texts compare byte by byte, as unsigned numbers. A
text that is the start of the other one is the smaller one. A `str` and a
`[]u8` can stand on either side.

`%` on two floats is the exact remainder with the sign of the left side, as the C
function `fmod` gives it. `x % 0.0` is not a number.

---

## 3. Static Type System & Exact Wire Layouts (`ir/types.go`)

### 3.1 Built-in Types & Sizes

| Category | Surface Syntax | 64-bit (`bin`/`native`/`gopkg`) | 32-bit (`wasm32`) | Notes |
|---|---|---:|---:|---|
| Unit & Bool | `void`, `bool` | `0 B`, `1 B` | `0 B`, `1 B` | `bool` is strictly `0` or `1` |
| Native Integers | `u8..u64`, `i8..i64`, `usize`, `isize` | `1..8 B` (`usize=8`) | `1..8 B` (`usize=4`) | Checked/explicit casts via `as` |
| Endian Wire Integers | `u16le`, `u32le`, `u64le`, `i16le..i64le`, `u16be..i64be` | `2..8 B` | `2..8 B` | Authoritative wire byte order in `@wire` structs |
| Floating-Point & Decimal | `f32`, `f64`, `Dec128` (`std.decimal`) | `4 B`, `8 B`, `16 B` | `4 B`, `8 B`, `16 B` | `Dec128` = exact scaled 128-bit fixed-point (`COMP-3` compatible) |
| Physical Units | `Duration`, `Bytes`, `Money` | `8 B` | `8 B` | Nominal types preventing raw-scalar unit mixups |
| `simd128` Values | `vec4f`, `vec4i`, `vec16u8`, `mat4f` | `16 B` (`mat4f=64 B`) | `16 B` (`mat4f=64 B`) | 16-byte aligned; lowers to WASM `v128` & C23 GNU vectors / AVX2 |
| Slices & Strings | `str`, `[]T`, `[]mut T` | `16 B` (`{ptr, len}`) | `8 B` (`{ptr, len}`) | Never reallocate implicitly; `[]mut T` lowers to `T * restrict` |
| Functions | `func(T) -> R`, `&func(T) -> R` | `8 B`, `8 B` | not supported | `func` starts unset; `&func` holds a closure and its captures by reference |
| Linear & Index Handles | `Fid`, `Idx<T>`, `Arena`, `chan<T>` | `4 B`, `4 B`, `24 B`, `8 B` | `4 B`, `4 B`, `12 B`, `4 B` | `Fid` & `Idx<T>` use `0xffff_ffff` niche so `?Fid` / `?Idx<T>` = `4 B` |
| Sum & Result Types | `enum E : u8 { ... }`, `?T`, `!T` (`T ! E`) | Unboxed inline | Unboxed inline | Exhaustive `match`; `return v;` wraps success, `fail e;` exits error |

#### Typed numeric expressions

An explicit floating-point type gives unsuffixed numeric literals their
precision. Each operation rounds at its own precision. For example,
`const rate: f64 = 44100` stores `44100.0`, `const half: f64 = 1 / 2`
performs floating-point division and `const gain: f32 = 16777217.0`
rounds to `16777216.0`. The same rules apply to local bindings and global
initializers.

An explicit suffix or cast controls where rounding happens. In
`(1 / 2) as f64` the division finishes in integers before the cast,
so the result is `0.0`. A decimal literal in an `f32` context rounds
directly to the nearest `f32`, with ties going to the even significand.
Writing an `f64` suffix first rounds the literal to `f64`.

### 3.2 Layout Attributes (`ir.ReprKind`)
- **`@wire(size=N, align=A)` (`ir.ReprWire`)**: Zero implicit compiler padding. Every field offset is the exact sum of preceding field sizes; if total byte width `!= N`, `frontend/sema.go` rejects the struct and prints the computed byte-offset table.
- **`@repr(c)` (`ir.ReprC`)**: Exact C23 ABI alignment and tail padding; emits `_Static_assert(sizeof(...) == ...)` in C23 and `const _ = uint(unsafe.Offsetof(...) - ...)` in `--target=gopkg`.
- **`@repr(packed)` (`ir.ReprPacked`)**: 1-byte field alignment without padding.

### 3.3 Scalar math

`math.f32_exp_approx(x)` estimates e raised to an `f32` exponent. For
example, `math.f32_exp_approx(0.0f32)` returns `1.0f32`. The result is
`f32`. Inputs of at least 89 return positive infinity and inputs at or
below −104 return positive zero. NaNs propagate. In an `@fastmath` PTX
reduction, the compiler splits the input into a power of two and a small
remainder before calling `ex2.approx`. This keeps extra precision for
large exponents and allows subnormal results.

`math.f32_exp2_approx(x)` estimates two raised to an `f32` exponent and
returns an `f32`. Use it for activations that allow small differences
between targets. The portable implementation reduces the exponent to an
integer and a fraction before evaluating a polynomial. In a PTX
`@fastmath` reduction, call it directly to use `ex2.approx.f32`. For example,
`math.f32_exp2_approx(3.0f32)` returns `8.0f32`. Inputs of at least 128
return positive infinity and inputs at or below −150 return positive zero.
NaNs propagate.

Use `math.hypot(x, y)` for a two-dimensional length and `math.tan(angle)`
for the tangent of an angle in radians. The `math` namespace also provides
`abs`, `sqrt`, `sin`, `cos`, `min` and `max`. Those six functions have short
names in the prelude. A local function with the same name takes precedence.

These operations take floating-point arguments. An `f32` call returns
`f32`. Mixing `f32` and `f64` returns `f64`. Bare `min` and `max` also accept
integers and preserve integer precision. Floating-point bounds propagate
NaNs and select negative zero for the minimum of opposite zeros.

When scalar `+`, `-`, `*`, `/` or `sqrt` produces a NaN from inputs that
are all numbers or infinities, strict arithmetic returns a quiet NaN whose
sign bit is target-defined: `amd64` produces negative quiet NaN (`0xffc00000`
for `f32`, `0xfff8000000000000` for `f64`), and `arm64` produces positive
quiet NaN (`0x7fc00000` for `f32`, `0x7ff8000000000000` for `f64`). Examples
include zero divided by zero and the square root of a negative number.
Operations on existing NaNs may propagate their payload. Code marked
`@fastmath` must not rely on this bit pattern.

Hosted C23 uses the platform math library. Portable binaries and Go packages
use Go math, and JavaScript uses `Math`. For the WebAssembly host interface,
see [scalar math imports](WEB_AND_GFX3D.md#scalar-math-imports).

---

### 3.4 Enum constructors and layout

Use a leading dot when the surrounding type identifies the enum. This works
in annotated bindings, return values and arguments, including the payload of
another constructor.

```kuda
pkg events
enum Level { Silent, Gain(u8), Wide(i64) }
enum Event { Stop, Set(Level) }

func initial() -> Event {
    let quiet: Level = .Gain(7)
    return .Set(quiet)
}
```

`Level.Gain(7)` and `.Gain(7)` take the same arguments. The compiler checks
the declared payload types after generic specialization. A missing or extra
argument produces `KD2040`. A tag alone cannot initialize a payload. A
variant with named fields takes them by name: `Shape.Rect.{ w: 2, h: 5 }`.

Only a `match` reads a payload. `Level.Gain(n)` names the elements by
position, `Shape.Rect { w, h }` names fields, and `_` skips an element. Each
name is a read-only copy. A `match` on an enum has an arm for every variant,
a `_` arm or an arm that is a name (`KD2301`). An arm with a condition does
not count, because the condition can be false.

For an inline tagged union, the tag starts at byte zero. Every variant uses
one payload offset, aligned for the most demanding member. Tuple elements
and record fields use their own alignment within that payload. For example,
a one-byte tag followed by either a byte or an `i64` puts both values at
offset 8. The union occupies 16 bytes. Layout follows by-value dependencies
regardless of declaration order. An enum that contains itself has no finite
size (`KD2504`). Store a slice of it or an index, because a payload cannot
hold a reference (`KD3001`).

#### Tuples

`(A, B)` is the type of a tuple and `(a, b)` is its value. A tuple has two or
more elements. Its elements have the offsets, and the tuple has the size and
the alignment, of a record with fields of the same types in the same order. Two
tuple types with the same element types in the same order are one type. The
elements of a tuple expression are computed from left to right.

```kuda
pkg spans

func split(xs: []u8, at: usize) -> ([]u8, []u8) {
    return (xs[..at], xs[at..])
}

func rest(xs: []u8) -> []u8 {
    let (_, after) = split(xs, 1)
    return after
}
```

`let (a, b) = value` gives a read-only name to each element, and `_` skips one.
A wrong count or a name that occurs twice produces `KD3304`. The rules for
borrowed values, linear values and zero values see through a tuple to its
elements.

### 3.5 No silent zero

A program must not obtain zero where it did not write zero, and must not
drop a failure. The self-hosted compiler enforces the rules below in
`check`, `verify` and `build`. The frozen Go compiler does not.

1. **A fallible result is used.** A call that can fail cannot stand as a
   statement, for `-> T ! E`, `-> !T` and bare `!` alike (`KD3203`).
   Propagate it with `?`, handle it, or write `let _ = call()`.
2. **A function that declares a value returns one.** Each path ends with
   `return`, `fail` or a tail value (`KD2016`). The self-hosted native
   compiler does not return a tail value yet. It stops with `KD2415` and
   asks for `return`.
3. **A declaration without an initializer needs a zero value.** A
   reference has none. Neither has a record that holds one without a
   default, a tuple with such an element, nor an enum whose explicit
   discriminants all differ from zero, nor an enum whose first variant
   holds a payload without a zero value (`KD2018`).
4. **A `match` takes every value** (`KD2301`). On literals it has a default
   arm: `_` or a name. On an enum or a `bool` it can have an arm for each
   case instead. An arm with a condition does not count.
5. **An implicit conversion keeps each value.** An integer widens within
   its signedness, and an unsigned integer widens to a larger signed
   type. Every other integer conversion, `f64` to `f32`, and a float to
   an integer need `as` (`KD2402`).
6. **A payload read follows a presence test.** `x.val` needs a test of
   `x.has_val`, `x.is_some()` or `x.is_none()` that still holds
   (`KD2017`). `x ?? fallback` and `x.unwrap_or(fallback)` need no test.
7. **A print field names a declaration.** `println("{name}")` is an
   error when nothing in scope has that name (`KD2002`).
8. **A `par` branch does not share a package variable through a call.**
   If one branch stores a package variable and another branch reads or
   stores it, the program is rejected even when a called function makes
   the access (`KD3007`). Atomic operations are exempt. `@guarded` on the
   declaration states that the program serializes access itself.
9. **A truth value and a number do not meet in one operator.** An
   arithmetic, bitwise, shift or comparison operator with a `bool` on one
   side and a number on the other is an error (`KD2015`), and so are unary
   `-` and `~` on a `bool`. `&`, `|`, `^`, `==` and `!=` take a `bool` on
   both sides. No other operator of these groups does. Mix them with a cast,
   as in `(f as u8) ^ 0x5a`.

[The standalone compiler guide](../kudac/standalone/README.md#rules-that-reject-a-silent-zero)
gives the exact conditions and the limits of each rule.

### 3.6 Deprecated functions

`@deprecated("message")` on a function marks it as replaced. The message
should name the replacement:

```kuda
pkg numbers

struct Tally { n: u64 }

@deprecated("use Tally.Total")
func Sum(t: &Tally) -> u64 { return t.Total() }

func (t: &Tally) Total() -> u64 { return t.n }
```

A call still compiles and runs as before. The self-hosted tools report it as
`KD7018` with the name and the message, for example
`KD7018 at byte 204: Sum is deprecated: use Tally.Total`. The attribute also
works on a method, whose name prints as `Tally.Total`. The frozen Go compiler
accepts the attribute and reports nothing.

- `kuda lint file.kd` reports calls of functions declared in the same file.
  With `--strict` a finding makes the command exit with status 1.
- `kuda check <dir>` also reports calls of functions declared in another file
  of the package or in a package that it imports. These lines are warnings.
  They do not change the exit status.

A deprecated function may call another deprecated function of its own package
without a report. [The standalone compiler
guide](../kudac/standalone/README.md#calls-of-deprecated-functions) lists the
calls that the tools cannot see.

## 4. Plan 9 Capability Namespaces (`ir/mir.go`)

### 4.1 Capability Mode Lattice & Prefix Subsumption
Access modes form a partial order (`ir.CapMode.Subsumes`):
$$\texttt{none} < \texttt{stat} < \{\texttt{ro}, \texttt{wo}\} < \texttt{rw} < \texttt{ctl}$$

Path prefixes subsume strictly along `/` boundaries (`ir.CapPrefixSubsumes`): `/fs` authorizes `/fs/journal` and `/fs/journal/active.wal`, but never `/fs2` or `/net`.
- Private functions (`func`) infer their `uses` row from transitive callees inside the module.
- Exported functions (uppercase initial letter, e.g. `EmitHeartbeat`, plus `main`) seal their `uses` row explicitly so `SigDigest` captures capability boundaries in `O(1)` during `gotreesitter/overlay` incremental `kuda check`.

### 4.2 Uniform Lowering Across Targets

| Construct | `c23` / `cellrun` (Linux OS) | `verify` (Hermetic Model Check) | `wasm32` + `js` (`gosx` Browser) |
|---|---|---|---|
| `rfork(flags) { ... }` | `clone3`/`unshare` (`CLONE_NEWUSER\|NEWNS\|NEWPID\|NEWNET`) + `pivot_root` | Lexical in-memory namespace table swap (`0` syscalls) | Scoped `Fid` capability table binding |
| `mount(srv, "/path", flags)` | `AF_UNIX` / `AF_VSOCK` `9P2000.L` (`cap9p`) + `open_tree`/`move_mount` | Binds `memfs.faulty` or `simclock.virtual` struct directly | Registers `/dom`, `/nav`, `/gpu` handler slot in JS `Fid` slab |
| `uses` Sandbox Synthesis | Emits Landlock ABI 1–7 ruleset + `52`-insn Seccomp-BPF (`ir.SandboxReceipt`) | Enforces declared capability bounds on test actions | Dead-code-eliminates unused JS host capability glue |

---

## 5. Zero-GC Stratified Memory Model (Zero `'a` Annotations)

Kuda guarantees memory safety without a garbage collector and without lifetime type variables via three local rules enforced in `frontend/sema.go`:

1. **Values & Linear Handles (`Type.IsLinear`)**: Primitives, `simd128` vectors, units, `Idx<T>`, and plain structs are `Copy` values. `Fid`, `Arena`, and `chan<T>` are linear move-only resources that must be consumed (`clunk(fid)` or `defer clunk(fid)`) before scope exit.
2. **Lexical `arena` Region Depths & Second-Class Views (`Type.IsView`)**:
   - Every `arena scratch(64KiB) { ... }` block increments `Local.ArenaDepth` (`0` = function frame, `1..k` = nested arenas) and resets its bump watermark in `O(1)` on scope exit (including early `return` / `fail`).
   - Borrowed views (`&T`, `&mut T`, `[]T`, `[]mut T`, `str`) are **second-class**: they flow *downward* into function arguments and loops, cannot be stored in structs that outlive their `ArenaDepth`, and can be returned from a function only when derived from an input parameter (`Arena` or input slice). Long-lived cyclic/graph edges use 4-byte `Idx<T>` slab indices.
3. **Exclusive access**. When a call borrows the same storage more than once and at least one borrow is mutable, the borrowed regions must be disjoint. This also applies to views carried in struct fields. C23 keeps the `T * restrict` pointer in each mutable slice.

#### Splitting a mutable slice

A range excludes its upper bound. The compiler accepts `process(buf[0..512], buf[512..1024])` and ranges with a shared index such as `process(buf[0..mid], buf[mid..n])`. The ranges can appear in either order. The following calls use the same split.

```kuda
pkg audio
func process(left: []mut u8, right: []mut u8) {}
func render(buf: []mut u8, mid: usize) {
    process(buf[0..mid], buf[mid..buf.len])
    let left = buf.split_at_mut_left(mid)
    let right = buf.split_at_mut_right(mid)
    process(left, right)
}
```

The two methods take one integer index and return ordinary mutable slices. They also work on mutable fixed arrays. The left method selects `[0..mid]` and the right method selects `[mid..buf.len]`. Use the same unchanged index for both. A repeated buffer, overlapping ranges such as `[0..513]` and `[512..1024]`, or unrelated bounds such as `[a..b]` and `[c..d]` produce `KD3002`. Two read-only views may overlap.

For a fixed byte array `a: [N]u8`, `a.as_bytes()` borrows all `N` bytes as a read-only `[]u8`. The view sees later writes to the array and cannot outlive it. Bind temporary arrays before taking a view. To write through a slice, take `a[..]` from a mutable array.

A range expression `a[lo..hi]` borrows the existing storage. It includes
`lo` and excludes `hi`. The endpoints are unsigned offsets. Each clips to
the length of the current view. A reversed range is empty. For a four-element
array, `a[2..99]` has two elements and `a[1..3][1..99]` has one. An omitted
end uses the length of the base, which is evaluated once. For example,
`get()[1..]` calls `get` once and `get()[1..get().len]` calls it twice.
A single index such as `a[4]` traps when it falls outside the view.
With `--proof-opt`, the compiler uses the clipped length to prove an
index safe, including when the parent is itself a slice.

For a fixed array `a: [N]T`, `a.len` is `N` as a `usize`. An expression
such as `rows[next()].len` calls `next()` once and checks the row index.

The self-hosted compiler `kudac` accepts `[]` as the initializer for a
zero-length fixed array `a: [0]T`. The full view `a[..]` is an empty slice.
Both lengths are zero, so neither has a valid index. The legacy stage-0
C emitter still produces an excess initializer for `let a: [0]u8 = []`.

Strings use UTF-8 byte offsets. For example, `"Aλ🎹".len` is 7 and
`str.index_of("Aλ🎹", "🎹")` returns 3. A missing match returns `-1` as
an `i64`. A byte view can split a multi-byte character. The JavaScript
backend returns valid text as a string and undecodable bytes as a
`Uint8Array` from a function that exports a `str`.

Converting a byte slice with `.as_str()` borrows its storage. The same
lifetime applies through copies, slices, optionals and either side of
`??`. A string literal has static storage. Returning a string made from
a local byte array gives `KD3002`. To return formatted text, accept the
buffer from the caller and return a view of the written prefix.

An element stored through a mutable slice must live as long as its
backing storage. For example, a collection backed by a caller's
`[]mut str` can hold a string literal or a string from the caller.
Storing a view of a local byte array there gives `KD3002`, even through
a generic method or a record field. Iteration preserves the element's
lifetime. Returning the element and returning a slice of the local
array that holds it have separate lifetime checks.

A global may hold a string literal or a string backed by a module-level
byte array. A record containing only those strings and owned values may
also be global. A function cannot retain a caller's string parameter in
a global. Copy the bytes into storage owned by the module first.

A method that initializes a view through `&mut` has the same lifetime and
alias checks as a function taking an explicit mutable reference. A direct
accessor can return a slice or string held by a local descriptor when its
buffer belongs to the caller. A view into an inline array still borrows
the descriptor itself.

#### Grouping borrowed views

A struct can group `[]T`, `[]mut T`, `&T`, and `&mut T` fields. Passing the struct copies the views. The referenced elements stay in their original storage.

```kuda
pkg audio
struct DrumTables { exp: [][2]f64, steps: []f64 }
struct DrumState { counters: []mut u32, phase: []mut f64 }
func DrumHit(state: DrumState, tables: DrumTables) {
    state.counters[0] = state.counters[0] + 1
    state.phase[0] = state.phase[0] + tables.steps[0] * tables.exp[0][1]
}
func hit(tables: DrumTables) {
    var counters: [1]u32
    var phase: [1]f64
    let state = DrumState.{ counters: counters[0..1], phase: phase[0..1] }
    DrumHit(state, tables)
}
```

A struct and its copies may live only as long as every borrowed field. You can return a view of caller-provided storage. Returning a view of a local array or local arena, placing a view struct in a global, or writing a shorter-lived view into an outer struct produces `KD3002`. The same check applies when a field is assigned after construction.

### 5.1 Parametric Generics, Transparent `@derive` & Multi-File Packages
- **Generics Monomorphization (`frontend/generics.go`)**: Generic `struct Box<T>`, `struct Pair<A, B>`, `enum Either<L, R>`, `type Alias<T> = ...`, and `func name<T, U>(...)` instantiate via call/expected-type/field-type inference (e.g. `let b: Box<i64> = Box.{ value: 100i64 }`, `pick_max(1.5f64, 3.25f64)`), lowering to mangled concrete `ir.*` defs (`Box__i64`, `pick_max__f64`) with `KD2501..KD2504`, `KD3001`, and `KD2301` diagnostics (`960 B` live C23 ELF).
- **Transparent `@derive(Eq, Wire, Debug, Json)` (`frontend/derive.go`)**: Synthesizes real callable `ir.Func`s — `<T>_eq(a, b) -> bool`, `<T>_wire_size() -> u32`, `<T>_wire_align() -> u32`, `<T>_debug() -> str`, `<T>_debug_fields() -> usize`, `<T>_to_json(v, out) -> usize` (zero-alloc pure-MIR encoder), and `<T>_json_schema() -> str` — inspectable via `kuda explain` (`3,968 B` live C23 ELF, `allocates: null`).
- **Multi-File Packages and Embedded Modules**: See [`PACKAGES_AND_STDLIB.md`](PACKAGES_AND_STDLIB.md) for `kuda.toml`, `.kuda/cache/` (`5.07x` warm speedup), 3-color DFS cycle detection (`KD5001`), `[capabilities]` enforcement (`KD4202`), and the 16 core `std.*` and 7 application `x.*` modules.

#### Generic specialization limits

Kuda reuses each concrete function, including recursive calls with the
same argument types. Independent calls in a package can share helpers
without increasing the nesting depth. A chain can introduce at most
256 new specializations. This limit follows calls across generic functions,
receiver methods and trait implementations.

The compiler reports `KD2504` for cycles in generic aliases, for excessive
depth and for generated names longer than 16 KiB. It also limits a compilation
to 8,192 specialized functions and 8,192 specialized records and enums.
If a type grows at every recursive call, move the varying part into a
value such as a slice or an arena index.

#### Methods on generic records and enums

A method can use the type parameters of its receiver. For example, calling
`box.Replace(9)` on a `Box<i64>` makes both the parameter and the return
value of `Replace` an `i64`.

```kuda
pkg boxes
struct Box<T> { item: T }

func (b: &Box<T>) Read() -> T { return b.item }
func (b: &mut Box<T>) Replace(x: T) -> T {
    let old = b.Read()
    b.item = x
    return old
}

func example() -> i64 {
    var box: Box<i64>
    let first = box.Replace(9)
    var copy = box
    copy.Replace(12)
    return first + box.Read() + copy.Read()
}
```

The example returns 21. Assigning a record copies its values, including
fixed arrays. A slice or a reference in a copied record still points to the
original storage. A method with an `&mut` receiver requires mutable storage.

Use the owner's parameter names in declaration order. To rename them, write
the same parameters after the method name, as in
`func (b: &Box<U>) Read<U>() -> U`. A method declared on a concrete type
such as `Box<i64>` applies only to that type. Different types may use the
same method name. The compiler selects trait implementations after it knows
the concrete receiver type.

The editor, the full compiler and the Kuda-written checker resolve names
in a generic signature before the first call. A parameter belongs to its
declaration. A separate function cannot use the `T` from `Box<T>`.
An unknown type gives `KD2005`. Repeating an explicit receiver parameter
or supplying the wrong number of type arguments gives `KD2501`.
Declaring the same generic method twice on one owner gives `KD2001`.

An `impl` block without a trait declares methods of a struct or an enum too.
`impl<T> Box<T> { ... }` gives them to every instance and
`impl Box<i64> { ... }` to that one. A function
with a first parameter `self` is a method. A function without it belongs to the
type, as in `Box.New(9)`. A name that a block declares and the type has already
gives `KD2803`.

A method with a body in a trait is the default for each `impl` that does not give
the method. A trait function without `self` is called on a type, as in
`T.Unit()`. The bounds `T: Eq` and `T: Ord` need no `impl`: a type satisfies `Eq`
if `==` accepts it and `Ord` if `<` accepts it. The
[guide of the native compiler](../kudac/standalone/README.md#methods-in-an-impl-block)
has a program for each form.

#### Phantom type parameters

A type parameter does not have to appear in a field. Such a parameter is
called phantom. It makes two types out of one layout, so the compiler can
reject a value from the wrong coordinate space, colour encoding or state.

```kuda
pkg spaces

struct World {}
struct View {}
struct Pos<S> { x: i64, y: i64 }
struct Shift<From, To> { x: i64, y: i64 }

func (p: Pos<S>) Gap(q: Pos<S>) -> i64 {
    return (p.x - q.x) * (p.x - q.x) + (p.y - q.y) * (p.y - q.y)
}

func Move<From, To>(t: Shift<From, To>, p: Pos<From>) -> Pos<To> {
    return Pos.{ x: p.x + t.x, y: p.y + t.y }
}

func example() -> i64 {
    let w: Pos<World> = Pos.{ x: 1, y: 2 }
    let toView: Shift<World, View> = Shift.{ x: 10, y: 0 }
    let v = Move(toView, w)
    let origin: Pos<View> = Pos.{ x: 8, y: 6 }
    return v.Gap(origin)
}
```

`example()` returns 25. `Pos<World>` and `Pos<View>` hold the same two numbers,
but they are different types. `v.Gap(w)` stops the build. The self-hosted
compiler reports:

```text
KD2015 type mismatch: expected Pos<View>, found Pos<World>
```

The parameter itself takes no memory and no instruction. Every instance has the
size and layout of the same struct without parameters. A function used with two
spaces is compiled once for each space, as for any other type argument.

These rules apply to phantom parameters and to all other type parameters:

- The compiler infers the type arguments of a call. It compares each declared
  parameter type with the argument, from left to right. `Pos<From>` with a
  `Pos<World>` sets `From` to `World`. A receiver counts as the first argument.
- A parameter that no argument sets comes from the type that the call must
  produce, for example `let p: Pos<World> = Zero()`. If that type is not known
  either, the self-hosted compiler reports `KD2503`. Add a type annotation.
- Type arguments appear in types, not in expressions. Write
  `let p: Pos<World> = Pos.{ x: 1, y: 2 }`.
- Two instances of a generic type never convert to each other. The same is true
  for references to them. To move a value to another space, use a function that
  returns the other type, or build a new value from the fields.
- `+`, `-` and the other operators do not apply to structs. Write a method for
  each operation that makes sense. Two positions have no sum, so do not define
  one.

Phantom parameters are not units. `@unit("m/s")` attaches a dimension to a
number, and the checker follows dimensions through arithmetic. A phantom
parameter has no arithmetic. It only keeps values apart, and the operations
come from the functions that you write.

The self-hosted compiler includes `std.space`, which defines positions,
directions, transforms and colours in this way. See the
[standard library reference](../site/docs/content/stdlib.md#stdspace-stdlibspacekd).

### 5.2 Package & Directory Layout (Go-Style Flat Packages)

Kuda uses a clean-break flat package layout anchored at `kuda.toml` (no `src/` wrapper directory and no quoted relative imports):

1. **One directory = one package**: `.kd` files live directly inside their package directory. Every `.kd` file in a directory must declare the same `pkg <name>` (`KD5005` on mismatch). Files named `*_test.kd` are excluded from regular builds and included when test compilation requests them.
2. **Module-root discovery**: A `kuda build` source path inside a module selects its enclosing package. The build includes sibling sources and resolves the same import graph as a directory build on C23 and WASM32. A source path outside a module remains standalone. Commands (`kuda build ./cmd/app`, `kuda run ./cmd/app`, `kuda check ./cmd/app`) walk upward from the target directory to locate the nearest `kuda.toml` module root, caching artifacts under `<module_root>/.kuda/cache/`.
3. **Module-rooted dotted imports only**:
   - `import std.<mod>` resolves an embedded standard library module (`KD5002` if unknown).
   - `import <module>.<subpkg>` (or `<module>.<a>.<b>`) resolves `<module_root>/<subpkg>/` (or `<module_root>/a/b/`).
   - `import <dep>` / `import <dep>.<subpkg>` resolves dependencies declared under `[dependencies]` in `kuda.toml`.
   - Quoted relative imports (`import "../foo"`, `import "./foo"`) are rejected in `.kd` packages with `KD5003`.
4. **Compiler-enforced `internal/` visibility (`KD5004`)**: Any package path containing an `internal` directory segment (for example `myapp.internal.engine` or `myapp.storage.internal.codec`) may only be imported by packages rooted at the parent of that `internal/` segment.
5. **Package-qualified symbol isolation & capitalization visibility**: Non-entry packages are isolated with unique `<pkg_mangle>__<sym>` prefixes during multi-package merging so distinct packages can share names (such as `storage.Open` and `raft.Open`, or `wire.Header` and `raft.Header`) with zero collision. Cross-package visibility follows Go-style capitalization: identifiers starting with an uppercase letter (`A`–`Z`) are exported across packages, while lowercase identifiers remain package-private.

### 5.2 Alef Structured Concurrency Across All 3 Runtimes
Lexical fork-join `par { ... }`, bounded `chan<T>` (`send`, `recv`, `try_send`, `try_recv`, `close`), and deterministic `alt { ... }` execute natively across every target without changing `.kd` source:
- **`emit/c23`**: Opt-in `#ifdef KUDA_NEED_CONCURRENCY` (`hello_cell.kd` stays `1,280 B` / `0` alloc); native zero-alloc `<pthread.h>` + `<stdatomic.h>` (`42/42` `allocates: null`), stack-captured `par` frames, and round-robin `alt` with a `seq_cst` Dekker coordinator.
- **`emit/js`**: Tree-shaken `__KudaChan` + `__kudaAlt` + transitive `async`/`await` (zero bytes added to `nav_loader.min.js` `1,417 B` / `796 B` gz or `gosx_island.kd`).
- **`emit/gopkg`**: Native Go `make(chan T, cap)`, `sync.WaitGroup` `par` (importing `sync` only when used), and `select` `alt`, keeping pure numeric leaves on `NOSPLIT` Plan 9 `.s` AVX2.

In C23 and generated Go packages, `par for i in lo..hi` splits the range into contiguous chunks and joins all workers before the next statement. Use `..=` to include the upper bound. Each iteration may write its own element, such as `out[i]`. Keep shared inputs read-only and avoid overlapping buffers. The frontend rejects direct writes to outer accumulators with `KD3007`.

In `par for i, value in input`, use the position `i` to write a distinct
output element. Two iterations may see the same `value`. Indexing shared
output by that value can race. Shadowing `i` or using a slice shifted
inside the loop also loses the disjointness proof. Both loop bindings
are immutable and must have distinct names. Generic functions keep
these rules and the same parallel scheduling request.

The default limit is four workers. Set `@budget(threads = M)` on the function to change it. The emitters cap each pool at 64 workers and the number of iterations. C23 uses zero-alloc M:N work-stealing cooperative fibers by default (`--runtime=pthread` for explicit 1:1 OS pthread opt-in). Cooperative fibers also respect `MaxFibers`. C23 runs a single chunk or a failed launch inline. Go uses goroutines and a wait group. Loops with nonlocal exits run sequentially. MIRI always visits iterations in ascending order.

#### CUDA kernels from `par for`

> **Standalone CLI (`v0.17.0+`):** The pure-Kuda standalone compiler supports `kuda build --target=ptx <input.kd> <output.ptx>`, emitting PTX 6.5 for `.target sm_75` directly without `--march`, `-o`, or `@export` (see [`kudac/standalone/README.md`](../kudac/standalone/README.md)). The `--march=sm_80`, `-o`, and `@export` interface documented below applies to the **archived** Go Stage-0 backend at git tag `bootstrap-go-archive` (`v0.15.1`).

*Archived Stage-0 interface (`bootstrap-go-archive`, `v0.15.1`):* save this as `axpy.kd` and run `kuda build --target=ptx --march=sm_80 -o axpy.ptx axpy.kd`.
The archived Go compiler emits PTX and a `.kdreceipt.json` file in pure Go. To check the
module with the NVIDIA toolkit, run `ptxas -arch=sm_80 axpy.ptx -o axpy.cubin`.

```kuda
pkg ops

@export("axpy")
func axpy(x: []f32, y: []mut f32, scale: f32) {
    par for i in 0..y.len {
        y[i] = x[i] * scale + y[i]
    }
}
```

Load `axpy.ptx` with the CUDA driver and look up `axpy`. Pass the device
addresses of `x` and `y`, the `f32` scale, then a `u32` element count `n`.
For `n > 0`, use a one-dimensional grid of `ceil(n / 256)` blocks of 256 threads.
Skip an empty launch. Other block widths work too. The driver copies argument
values from the pointers in the launch parameter array.

The same source can produce a CPU reference with
`kuda build --target=gopkg --purego -o ops axpy.kd`. Use `@target(ptx)` to
restrict an export to PTX. The default CUDA target is `sm_80`. Choose `sm_75`
for Turing or set `--march` to another supported CUDA architecture.

The elementwise PTX target accepts pure, void `@export` functions with one parallel
loop from zero to a slice length. Use `usize` indices for both elementwise
and reduction loops. Each thread owns one index. It can read or
write that index on any slice, use local `f32` variables, compare them in
`if` statements, and evaluate `+`, `-`, `*`, `/`, `math.sqrt` and `math.abs`.
Floating-point operations use separate round-to-nearest instructions.

Use `u32` for raw words, counters and packed weights. Elementwise kernels
can copy and fill `u32` slices, use private `u32` locals and combine words
with `&`, `|` and `^`. For example, `dst[i] = src[i] & mask` keeps only the
bits selected by a `u32` scalar. These operations preserve the requested
bits through integer loads and stores. Unsigned addition, subtraction and
multiplication wrap modulo 2³². For example, `counter[i] = counter[i] + 1u32`
increments each word independently and takes `0xffffffffu32` to zero.
A left shift takes a constant `u32` count from 0 through 31. This includes
shifts generated when the optimizer replaces multiplication by a power
of two. Division, remainder, variable shifts, right shifts and conversions
between `u32` and `f32` are outside this elementwise subset.

The compiler rejects other indices, calls, unsupported attributes and
nonlocal control flow. PTX builds cannot use `--attest`, `--profile` or `--emit-abi`.

The caller must satisfy the launch contract for every elementwise entry.

1. Pass each parameter in declaration order. A slice is one 64-bit device
   address. A scalar is an `f32` or `u32`. Append the common `u32` length once.
2. Give every slice the same number of elements. Each element is `f32`, `u32`
   or a flat `@repr(c)` record of `f32` fields in declaration order. A record
   counts as one element. Use the receipt to check field offsets.
3. Provide four-byte-aligned, live device buffers. A writable slice must
   be disjoint from every other argument. Keep the buffers alive through
   stream completion. The generated kernel checks the index against `n`.
   It cannot check allocation sizes or aliasing through the driver ABI.

To run several independent elementwise jobs in one launch, add
`--ptx-groups=N` to the build command. This adds an entry named
`axpy_grouped` alongside `axpy`. Each job may have its own length and
scalar values. Choose a capacity `N` from 1 through 32. Adding the flag
reserves the `_grouped` name for each kernel in the module.

1. Arrange each job's arguments in declaration order, with eight-byte
   alignment for addresses and four-byte alignment for scalars. Append
   the `u32` length, then round the size up to a multiple of eight.
   For `axpy`, the offsets of `x`, `y`, `scale` and `n` are 0, 8, 16 and 20.
   Each descriptor occupies 24 bytes.
2. Pass exactly `N` descriptors as one eight-byte-aligned argument by
   value. The array may use up to 4096 bytes. Zero unused descriptors.
3. Use `grid.x = ceil(maxLength / 256)`, `grid.y = numberOfJobs` and
   `grid.z = 1` with blocks of 256 threads along x. Launch at most `N` jobs.
   Skip a batch with no work. A job with zero length performs no memory accesses to slices.
4. Keep writable buffers disjoint across jobs and arguments. Jobs can
   share read-only inputs. Keep all device storage live through completion.

#### Sharing scalar math between kernels

Define a helper in the same module when several kernels use one formula.
For example, place this function after `pkg ops` and call
`attenuate(x[i], scale)` in the `axpy` loop above.

```kuda
func attenuate(v: f32, scale: f32) -> f32 {
    var weight: f32 = scale
    if v < 0.0f32 {
        weight = 0.0f32
    }
    return v * weight
}
```

PTX inlines these calls in elementwise maps and in both passes and the
scalar calculation of a block reduction followed by a map. Evaluate slice
reads in the caller and pass their values. Each call gets its own local
variables. The helper adds no kernel arguments or device entry point.

Use a pure function without `@export`, tasks, contracts or capabilities.
All parameters, locals and the result must be `f32`. Use assignments to
local variables, comparisons, conditionals, the supported scalar operations
and one final `return`. The helper cannot call another user function or
access a slice. Row reductions still require the expression in the loop.

#### CUDA row reductions and grouped launches

Build this matrix-vector product with
`kuda build --target=ptx --ptx-groups=8 -o mv.ptx mv.kd`.

```kuda
pkg mv

@fastmath
@export("mv")
func mv(w: []f32, x: []f32, y: []mut f32) {
    par for row in 0..y.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            sum = sum + w[row * x.len + j] * x[j]
        }
        y[row] = sum
    }
}
```

For `mv`, pass the device addresses of `w`, `x` and `y`, then two `u32`
values for rows and columns. The matrix has `rows * columns` elements in
row-major order. The vector has `columns` elements and the output has
`rows` elements. Launch `ceil(rows / 4)` blocks of exactly 128 threads.
Skip zero rows. A zero-column product writes zero to every output.

One warp sums each row. Lane `l` visits columns `l, l + 32, ...`. The
lanes combine partial sums at distances 16, 8, 4, 2 and 1. This changes
the addition order, so the compiler requires `@fastmath`. The products
and additions still round separately. A serial CPU sum can differ in its
last bits. Build the same source with `--target=gopkg --purego` to compare.

To reuse one input in two projections, initialize two `f32` sums to
positive zero before the column loop. Finish the loop body with one
addition per sum, in declaration order. Both terms can use the same
temporary values. Neither term may read either running sum. Combine the
two totals after the loop.

```kuda
pkg projections

@fastmath
@export("mix")
func mix(a: []f32, b: []f32, x: []f32, y: []mut f32) {
    par for row in 0..y.len {
        var left: f32 = 0.0f32
        var right: f32 = 0.0f32
        for j in 0..x.len {
            let i = row * x.len + j
            let v = x[j]
            left = left + a[i] * v
            right = right + b[i] * v
        }
        y[row] = left * right
    }
}
```

The paired kernel uses the same launch shape as `mv`. Grouped launches
and indexed matrix banks also support pairs. Block, batch and split
variants require a single sum.

For a small number of wide rows, try `--ptx-block-rows`. This option
adds `mv_block` alongside `mv` for a single `@fastmath` row sum. Launch one
block per row with exactly 256 threads. Thread `i` visits columns
`i, i + 256, ...`. Each of the eight warps sums its partials as above.
The first warp sums those eight results and 24 zeros in the same tree.
Thread zero writes the result. This order can differ from the warp
version. The arguments are identical, so callers can measure both.

To share matrix reads across several vectors, build with
`--ptx-batch-rows=4`. This adds `mv_batch` for a plain `@fastmath` row sum
with a row-major matrix and a direct store of the sum. The width can be
2 through 8. Each warp computes one row for up to that many vectors,
with the same rounding and reduction order as `mv`. Scalar parameters and
all matrix inputs are shared. Every input indexed by the column alone is
now a contiguous `[batch][columns]` buffer. The output is `[batch][rows]`.

Pass the usual arguments followed by a `u32` batch count. With width 4,
launch `(ceil(rows / 4), ceil(batch / 4), 1)` blocks of 128 threads. A
partial last group reads and writes only the remaining vectors. Skip
empty batches and zero rows. Split batches across launches if the grid's
Y dimension would exceed the device limit. The grouped and block variants keep their
original arguments and do not use the batch count.

To choose matrices on the device, use `--ptx-indexed-rows`. For example,
`mv_indexed` can run the same vector against matrices 7, 2 and 7 in
that order. Pass the usual `mv` arguments, then the following arguments.

1. A device pointer to the `u32` matrix IDs, one per output slot.
2. The number of slots and the number of matrices in each bank, both `u32`.
3. One `u32` byte stride per input slice in parameter order. Omit scalars
   and the output. Use zero to broadcast an input across all slots.
   Compute byte sizes in 64 bits and check they fit before converting to
   `u32`. Truncating 4 GiB to zero would broadcast the first input.

For a bank of eight tightly packed f32 matrices, pass IDs `[7, 2, 7]`,
counts `3, 8` and strides `rows * columns * 4, 0`. To give each slot its
own vector, change the last stride to `columns * 4`. The output contains
`3 * rows` values in slot order. An ID selects the same bank position for
all matrix inputs. A vector indexed by the column alone follows the slot.

Launch `(ceil(rows / 4), slots, 1)` blocks of 128 threads. Each grid
dimension must fit the device. Skip empty grids. A slot with an ID outside
the bank leaves its output untouched. A nonzero stride must cover a full
matrix or vector and preserve its load alignment. The kernel skips stores
for invalid strides. Supply aligned base addresses and buffers large enough
for all accessed data. The compiler adds this entry for `@fastmath` row sums
with at least one matrix, only row-major matrix inputs and no separate
row-sized buffers in the final map. Existing entry points keep their ABI.

Omit `@fastmath` to visit the columns of each row in source order. One
thread computes a whole row. Launch `ceil(rows / 128)` blocks of 128
threads. This order matters when large positive and negative terms cancel.

All three variants accept `f32` parameters and an expression in the final
store. For example, this kernel adds a scaled product to an existing
output. It reads the original output after the loop, even for zero columns.

```kuda
pkg projections

@export("apply_rows")
func apply(weights: []f32, x: []f32, scale: f32, out: []mut f32) {
    par for row in 0..out.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            sum = sum + weights[row * x.len + j] * x[j]
        }
        out[row] = out[row] + scale * sum
    }
}
```

Pass each scalar by value in parameter order. After the inner loop, each
row can also read and write extra buffers with one element per row. Use
the row index directly on these buffers. They can contain `f32` values or
flat `@repr(c)` records of `f32` fields. Column temporaries and buffers
from the inner loop go out of scope. The final statements execute once
per row, even for zero columns. Keep writable buffers disjoint from one
another and from the inputs.

For a column-major matrix, use `j * out.len + row`. For example, each
column here contains one expert's output vector. The loop weights the
experts in order and updates the previous value for the next call.

```kuda
pkg blend

@export("blend")
func blend(m: []f32, x: []f32, previous: []mut f32, out: []mut f32) {
    par for row in 0..out.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            sum = math.fma(m[j * out.len + row], x[j], sum)
        }
        out[row] = previous[row] + sum
        previous[row] = sum
    }
}
```

With source-order rows, `sum = math.fma(a, b, sum)` rounds the product
and addition together. Use `sum = sum + a * b` for two roundings. The
latter form also works with `@fastmath`. The compiler rejects explicit
fused accumulation under `@fastmath`.

The inner loop may define single-assignment locals before the update.
Use the column index for vector inputs and `row * x.len + j` for a
row-major matrix. A grouped scale or packed word can use either matrix index
divided by a constant power of two, for example `scales[i / 8]`.
Supply `ceil(rows * columns / 8)` scales in that case. Each input must use
just one indexing pattern. Read-only inputs can be `f32` values, flat
`@repr(c)` records of `f32` fields, `u32` words or `u16` elements. Widen
each `u16` with `as u32` before arithmetic. To unpack a `u32`, use constant
masks or constant shifts from 0 through 31, for example
`((q >> 4u32) & 15u32) as f32`. A `u32` shift count may also use the
flat matrix index modulo a power of two up to 32, cast to `u32`, or a
masked word. The compiler must prove the count remains in 0 through 31,
including after multiplication or a left shift by a constant.
To load a BF16 weight stored in `w: []u16`,
use `math.f32_from_bits((w[i] as u32) << 16u32)`. This places the bits in
the high half of an `f32` and clears the low half. Each load reads just
two bytes, including the last weight in an odd-width row.

The column count is in elements of the vector slice, including whole
records. Align `u16` buffers to two bytes and records with a stride divisible
by 16 to 16 bytes for vector loads. Other buffers require four-byte alignment.
All offsets and the product of both dimensions and the largest stride must
fit in 64 bits.

`--ptx-groups=N` adds `mv_grouped`. Omit the flag for the single entry.
Use a capacity from 1 through 32. The entire argument must fit in 4096
bytes. To launch several independent products together, follow these steps.

1. Prepare an array of exactly `N` descriptors aligned to eight bytes. A
   descriptor contains each `u64` device address and `f32` scalar in
   parameter order, then `u32 rows` and `u32 columns`. Align each field to
   its size and round the stride up to eight bytes. The `mv` descriptor is
   32 bytes. For `apply_rows` the stride is 40 bytes with four bytes of
   padding after `scale`. Zero unused slots.
2. Pass the array by value as the kernel's only argument. With the CUDA
   driver, `kernelParams[0]` points to the host array. No upload is needed.
3. Use `grid.x = ceil(maxRows / 4)` with `@fastmath` or
   `grid.x = ceil(maxRows / 128)` for source order. Set
   `grid.y = numberOfJobs` and `grid.z = 1`. Every block has exactly
   128 threads along x. Each job can have different
   dimensions. Launch at most `N` jobs. Skip an empty batch.
   With `--ptx-block-rows`, `mv_block_grouped` takes the same array.
   Set `grid.x = maxRows` and use 256 threads per block for this entry.
4. Keep every output disjoint from all other buffers across the batch.
   Read-only inputs may be shared. Keep device storage live through stream
   completion. The driver cannot check the supplied allocation sizes.

#### Splitting a column-major sum on CUDA

The following kernel multiplies a transposed four-bit matrix by a vector.
Each `u32` holds eight weights, starting with the low four bits. One
scale covers 64 consecutive weights. The groups continue across column
boundaries, so the last word and scale may cover a partial group.

```kuda
pkg transpose

@fastmath
@export("q4_transpose")
func q4_transpose(packed: []u32, scales: []f32, x: []f32, out: []mut f32) {
    par for row in 0..out.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            let i = j * out.len + row
            let q = packed[i / 8]
            let shift = ((i % 8) as u32) * 4u32
            let v = (((q >> shift) & 15u32) as f32) - 8.0f32
            let xs = x[j] * scales[i / 64]
            sum = sum + v * xs
        }
        out[row] = sum
    }
}
```

Build with `kuda build --target=ptx --ptx-split-rows -o transpose.ptx transpose.kd`.
The flag adds split entries to an `@fastmath` sum with a column-major
input and a single final assignment `out[row] = sum`. The ordinary
entry remains available. Choose a partition count `parts` from 1 to 256.

1. Skip the launch for zero rows. Use `ceil(rows * cols / 8)` words,
   `ceil(rows * cols / 64)` scales, `cols` vector elements and `rows`
   output elements. For more than one partition, allocate
   `parts * rows` additional `f32` elements for partial sums.
2. Launch `q4_transpose_parts` with 256 threads and grid
   `(ceil(rows / 32), parts, 1)`. Pass the ordinary arguments, including
   `u32 rows` and `u32 cols`. Replace the output address with the partial
   sums address when `parts > 1`. Each plane writes its own contiguous
   `rows` elements. No initialization or atomic updates are needed.
3. For a row count divisible by eight, `q4_transpose_parts8` can replace
   the previous launch. Use 256 threads and grid
   `(ceil(rows / 256), parts, 1)` with the same arguments. Each thread
   shares input loads across eight adjacent rows. Kuda emits this entry
   only when all matrix inputs use column-major groups of at least eight
   and all field offsets use the column-major index modulo 1, 2, 4 or 8.
   The entry returns without writing if the row count is incompatible.
4. For more than one partition, launch
   `q4_transpose_finish(partials, out, rows, parts)` with 128 threads and
   grid `(ceil(rows / 128), 1, 1)` on the same stream. Pass two distinct
   device addresses followed by two `u32` counts. Keep partials disjoint
   from all inputs. With one partition the first launch writes the result
   directly.

For short column ranges, `--ptx-split-rows` also emits a direct
`q4_transpose_tile4` entry. Pass the ordinary arguments and launch 128
threads per block with grid `(ceil(rows / 32), 1, 1)`. No scratch buffer
or finish launch is needed. Each of the four warps starts at its own
column (0 through 3) and advances by four. Warp zero adds the four
partial sums in increasing warp order. This layout lets callers preserve
that order when migrating an existing four-warp reduction.

A fixed partition count and entry use a fixed summation order. Changing
either can change rounding. An empty column range produces zeros.

#### Finding the first maximum in each row on CUDA

Build `selectrows.kd` with
`kuda build --target=ptx --ptx-split-rows -o selectrows.ptx selectrows.kd`.

```kuda
pkg selectrows

@export("argmax")
func argmax_rows(logits: []f32, ids: []mut u32) {
    par for row in 0..ids.len {
        let width = logits.len / ids.len
        let start = row * width
        var best: usize = 0
        for j in 1..width {
            if logits[start + j] > logits[start + best] {
                best = j
            }
        }
        ids[row] = best as u32
    }
}
```

Keep the strict comparison and the zero initial index. Ties, including
signed zeros, keep the first occurrence. An initial NaN stays first.
Later NaNs never win. A zero-width row returns zero without reading input.
For zero rows, skip the launch.

Pass a row-major `f32` matrix, a separate `u32` output per row, then the
row and column counts as `u32`. The column count equals
`floor(logits.len / ids.len)`. Any trailing elements are ignored. Use
64-bit device pointers, allocate space for the full matrix and launch
`argmax` with one block of 256 threads per row. With `--ptx-groups=N`,
`argmax_grouped` takes N descriptors of 24 bytes in the same field order.
Use grid Y to select a job and grid X for its rows.

For a few wide rows, `--ptx-split-rows` adds two entries. Choose a `u32`
part count from 1 through 256. Allocate two separate scratch buffers of
`rows * parts` four-byte elements each, one for values and one for indices.
Keep them disjoint from the input and output. Launch both kernels on the
same stream with 256 threads per block and the same row and part counts.

1. Launch `argmax_parts(logits, values, indices, rows, cols, parts)`
   with grid `(rows, parts, 1)`.
2. Launch `argmax_finish(values, indices, ids, rows, parts)` with grid
   `(rows, 1, 1)`. Read the winning column indices from `ids`.

The scratch contents are private to this pair. Grouped launches use the
single-kernel form. Measure both forms for your matrix size and device.

#### Rank a small vector on one CUDA warp

Select up to 32 distinct indices by key and return a score for each.
For example, build this router with
`kuda build --target=ptx --march=sm_75 -o routes.ptx routes.kd`.

```kuda
pkg routes

@fastmath
@export("route")
func route(x: []f32, bias: []f32, ids: []mut u32, weights: []mut f32, scale: f32) {
    if x.len > 256 || ids.len > 32 || ids.len > x.len { return }
    var total: f32 = 0.0f32
    for t in 0..ids.len {
        var best: usize = x.len
        var bestKey: f32 = 0.0f32
        var bestScore: f32 = 0.0f32
        for j in 0..x.len {
            var available = true
            for u in 0..t {
                if ids[u] == (j as u32) { available = false }
            }
            if available {
                let score = 1.0f32 / (1.0f32 + math.f32_exp_approx(-x[j]))
                let key = score + bias[j]
                if best == x.len || key > bestKey {
                    best = j
                    bestKey = key
                    bestScore = score
                }
            }
        }
        ids[t] = best as u32
        weights[t] = bestScore
        total = total + bestScore
    }
    for i in 0..ids.len {
        weights[i] = weights[i] / (total + 1.0e-20f32) * scale
    }
}
```

Launch `route` with one block of 32 threads. Pass the four device
pointers and `f32` scale in declaration order, then two `u32` counts
for `x.len` and `ids.len`. Provide one bias per input and one weight per
rank. A null bias pointer in the PTX launch supplies positive zeros.
Give the portable function a slice of zeros for the same effect. Keep
both output slices disjoint from each other and from the inputs.

The guard is part of the pattern. Replace 256 with a positive integer
through 256 to specialize the number of registers per lane. Out-of-range
counts and zero ranks write nothing. With `--ptx-groups=N`, launch
`route_grouped` with grid `(1,N,1)`. Each descriptor has the same
fields at byte offsets 0, 8, 16, 24, 32, 36 and 40 and a 48-byte stride.

Keep the serial loops and strict comparison as shown. A tie keeps
the first remaining index. A NaN key wins only if that index is the
first still available, just as in the serial scan. The score, key and
final weight expressions may use supported scalar operations. The first
two read only the current inputs, scale and optional maximum, and the
key may use the score. The final expression can read the current weight,
total and scale. Total accumulates the selected scores in rank order.

For softmax scores, insert the following scan before `var total`, then
use `let score = math.f32_exp_approx(x[j] - mx)`. Approximate math can
change the ranking of close scores across targets.

```kuda
var mx: f32 = math.f32_from_bits(4286578688u32)
for i in 0..x.len {
    if x[i] > mx { mx = x[i] }
}
```

#### CUDA block reductions followed by a parallel loop

Use one block to compute a sum and apply it to every element without
writing the sum to device memory between launches. For example, build
this normalization function with `kuda build --target=ptx --ptx-groups=3 -o norm.ptx norm.kd`.

```kuda
pkg blocks
@fastmath
@export("normalize")
func normalize(x: []f32, width: f32, y: []mut f32, eps: f32) {
    var sum: f32 = 0.0f32
    for j in 0..x.len {
        let square = x[j] * x[j]
        sum = sum + square
    }
    let mean = sum / width + eps
    var scale: f32 = 0.0f32
    if mean > 0.0f32 {
        scale = 1.0f32 / math.sqrt(mean)
    }
    par for i in 0..y.len {
        y[i] = x[i] * scale
    }
}
```

Initialize one `f32` sum to positive zero. The first loop may read only
its current element, define private scalar values and end with
`sum = sum + term`. Between loops, use only scalar expressions and
conditionals. The last loop follows the elementwise rules above.
`@fastmath` allows a parallel sum in a different order from the source.
All lanes participate, even for slices shorter than a warp.

1. For `normalize` use one block of 256 threads along x. Pass the
   elementwise arguments in source order, followed by the common `u32`
   element count. In this example `width` is that same count as an `f32`.
2. For `normalize_grouped` pass the full descriptor array by value. Use
   `grid = (1, numberOfJobs, 1)` with one block of 256 threads per job.
   Align each pointer to eight bytes, each scalar and count to four bytes,
   and round each descriptor size up to a multiple of eight. Here the
   fields are `x`, `width`, `y`, `eps` and the element count at offsets
   0, 8, 16, 24 and 28. Each descriptor occupies 32 bytes.
3. Observe the same capacity, allocation and disjointness rules as for
   grouped row reductions. Different jobs can have different lengths.
   A zero-length job writes nothing.

#### Repeating a block reduction over rows

Use `--ptx-rows` to apply the same function to independent rows of a
matrix. For example, `kuda build --target=ptx --ptx-rows --ptx-groups=3 -o norm.ptx norm.kd`
keeps both entries above and adds `normalize_rows` and
`normalize_rows_grouped`. Only the reduction followed by a map has
these extra entries.

1. Pass the declared arguments, then two `u32` counts for rows and
   elements per row. Launch `grid = (rows, 1, 1)` with 256 threads per
   block. Skip the launch when the grid would have zero rows.
   Provide `rows * elementsPerRow` elements for each non-broadcast
   slice. Each block sees one contiguous row. Byte sizes and offsets
   must fit the allocation and a 64-bit device address. A job whose
   row-major byte count overflows 64 bits writes nothing.
2. For `normalize_rows_grouped` use one array of three descriptors.
   Each holds `x`, `width`, `y`, `eps`, rows and elements per row at byte
   offsets 0, 8, 16, 24, 28 and 32. The stride is 40 bytes. Use
   `grid = (maxRows, numberOfJobs, 1)`. Jobs may have different widths
   and row counts. Empty jobs and excess blocks do no work.
3. Scalars are shared across rows of one job. To give each row its own
   value, pass an immutable slice and read `bias[0]` or a record field
   such as `controls[0].scale` inside either loop. With `--ptx-rows`
   this uses one element per row. For the original single-row entries,
   supply one element per nonempty job. A slice read this way cannot
   define the loop length or also use the loop index. Mutable slices
   always use the loop index. Keep writable storage disjoint across all
   parameters, rows and jobs.

### 5.3 Deep Core Primitives (`frontend/`, `emit/c23/`, `emit/wasm32/`, `verify/`)

All six core language ergonomics lower cleanly onto existing `ir/` nodes with zero new grammar conflicts:

- **First-Class Built-In `@grad` Autodiff (`frontend/grad_lower.go`)**: Functions annotated `@grad` automatically synthesize a pure, zero-alloc `<name>_grad` companion directly inside `frontend.Lower` (appending `d_<param>: []mut T` gradient outputs for float scalar/slice params, `AssertFacts: [allocates == none]`, pure zero-libm `__kuda_ad_{exp,log,sin,cos,tanh,sigmoid,relu}_f{64,32}` + `ir.MathUnary` helpers; impure targets fail with `KD2602`). Supports `+ - * /`, unary `-`, `if`/`else`, constant-bound `for` (unrolled up to 256), and dynamic additive reductions.
- **Design-by-Contract `@requires` / `@ensures` (`frontend/contracts.go`, `verify/contracts.go`)**: Accepts unquoted (`@requires(d != 0)`) or quoted compound expressions (`@requires("lo <= hi && x >= 0")`, `@ensures("result >= lo && result <= hi")`). Typechecks strictly (`KD2601`), lowers entry/exit assertions, and feeds `verify.CheckModuleContracts` + `verify.EmitContractLean` classifying obligations as `PROVEN_STATIC` (guard-elision eligible + Lean 4 theorem), `COUNTEREXAMPLE` (concrete minimal witness), or `RUNTIME_GUARD_REQUIRED`.
- **Guard proofs** let the verifier remove redundant checks after a guard whose failure branch exits. For example, `guard idx < buf.len else { return 0 }` proves that an unsigned index is in bounds. For signed indices also require `idx >= 0`. A second guard on `denom != 0` proves division and remainder safe from zero. Reassigning the index, slice or divisor, including through an alias, can invalidate the corresponding proof.
- **Typed `cap` Schema Synthesis (`frontend/cap_synth.go`)**: `cap Name at "/path" { file|dir "entry": mode T }` synthesizes `Name_MOUNT`, `Name_<entry>_PATH`, and capability-annotated openers `Name_open_<entry>() -> Fid uses /path/<entry>:<mode>` checked by the Plan 9 `uses` lattice (`KD4201`) and linear `Fid` rules (`KD3003`).
- **Compile-Time Constant Folding (`frontend/consteval.go`)**: Multi-pass fixed-point evaluation of arithmetic, bitwise, shift, comparison, logical, `@sizeof(T)`, `@offsetof(S, f)`, casts, `const` refs, and dimensional unit math (`5s + 250ms`, `64KiB * 4`, `$10.00 / $2.50`) in `const` defs, `arena` capacities, enum discriminants, and struct defaults.
- **Physical Units, `?T` Optionals, Enum Payload `match`, SIMD & `str`/`arena` Intrinsics**:
  - Use matching units for addition, subtraction and comparison. Multiply a quantity by an integer in either order or divide it by an integer. A ratio of two `Bytes` values yields `u64`. A ratio of two `Duration` values or two `Money` values yields `i64`. Use `money_mul_bps(m, bps)` for overflow-safe 128-bit scaling with half-away-from-zero rounding.
  - A type annotation never supplies a missing unit. For example, `let sizes: [2]Bytes = [1KiB, 2KiB]` is valid. Replacing either element with a plain number triggers `KD2101` in both the editor and the compiler.
  - Optionals: `opt.is_some()`, `opt.is_none()`, `opt.unwrap_or(fallback)`, and null-coalescing `opt ?? fallback` across tagged and niche representations (`emit/c23` and `emit/wasm32`).
  - Enum payload `match` destructuring (`Shape.Circle(r) => ...` and `.Circle(r) => ...`) in `let`, `return`, and tail expressions.
  - Vectors: `vec4f`/`vec4i`/`vec16u8` constructors, infix `+ - * /`, `mat4f * vec4f`, `.x/.y/.z/.w` lanes, plus `clamp`, `hsum`, `lane0..3`, `fma`, `dot`, `cross`, `load`, `store`, `mat4_mul`.
  - Intrinsics & dot methods: `str.{len,eq,starts_with,contains,index_of,parse_i64}` (`-> ?i64`), zero-alloc `str`/`[]u8` dot methods (`s.bytes()`, `b.as_str()`, `s.trim()`, `s.contains(sub)`, `s.starts_with(pre)`, `s.ends_with(suf)`), `arena.alloc_bytes(a, n)` (`-> []mut u8`, preserves `ArenaDepth` -> `KD3002`), and `arena.remaining(a)`.
- **Real Plan 9 Lexical Namespace Runtimes & Attenuation Prover**:
  - `emit/c23` (`#ifdef KD_NEED_PLAN9_NS`, opt-in so `hello_cell.kd` stays **`1,280 B` / `zero_alloc=true`**): stack-snapshotted `kd_ns_t` (16 mounts) + static `kd_memfs_file_t` slab (32 files x 1,024 B), `rfork` unwind across normal exit / early `return` / `defer` / `fail`, `MREPL`/`MBEFORE`/`MAFTER` `bind` union resolution, and full `p9.{open,read,write,stat,clunk,walk,ctl}` mode enforcement (`11,840 B` `rfork` isolation ELF, `11,200 B` `bind` union ELF, `22,464 B` SIMD/str/arena/money ELF — all `zero_alloc=true`).
  - `emit/wasm32`: opt-in balanced `p9.{rfork_enter,rfork_exit,mount,bind}` host imports (`305 B` test module, `0 B` delta on pure modules) and zero-import freestanding `simd128` (`0xFD`) + `str.*` + `arena.*` + `money_mul_bps` (`2,079 B` live Node PASS).
  - `verify.VerifyNamespaceAttenuation`: proves monotonic capability attenuation across `rfork`/`mount`/`bind` and callees, rejecting path/mode escalations with concrete witnesses.

### 5.4 Capability-Gated OS, Filesystem, CLI, Clock, CSPRNG & String-Slice Primitives (`frontend/`, `emit/c23/`, `check/`)

To build standalone real-world CLI tools (such as `examples/kdgrep/`) with **zero heap allocations (`allocates: null`)** and **zero ambient authority**, Kuda exposes opt-in POSIX/Linux builtins gated strictly behind `#ifdef KD_NEED_OS_IO` (so `examples/hello_cell.kd` stays **`1,280 B` / `zero_alloc=true`**):

| Builtin | Signature | Required `uses` Row | Notes |
|---|---|---|---|
| `os.argc` / `os.argv` / `os.exit` | `() -> usize`, `(usize) -> str`, `(i32) -> void` | Pure | Bounds-safe `""` on OOB `argv` |
| `os.env` | `(name: str) -> ?str` | `/env:ro` (`KD4201`) | 256 B stack buffer + `getenv`, `0` malloc |
| `os.random` | `([]mut u8) -> !void` | `/rand:ro` (`KD4201`) | Fill the whole slice from the system's random source. Discard the bytes on error. |
| `fs.exists` | `(path: str) -> bool` | `/fs:stat` (`KD4201`) | 4,096 B stack buffer + `access(F_OK)` |
| `fs.read_file` | `(a: arena, path: str) -> ![]u8` | `/fs:ro` (`KD4201`) | Propagates `ArenaDepth` (`KD3002` on escape); `open`/`fstat`/`kd_arena_alloc`/`read` |
| `fs.write_file` | `(path: str, data: []u8) -> !usize` | `/fs:wo` (`KD4201`) | Rejected under `/fs:ro`; full write loop + `close` |
| `fs.create_executable` | `(path: str, data: []u8) -> !usize` | `/fs:wo` (`KD4201`) | Create exclusively, with Unix mode `0700` subject to umask. An existing file or final symlink causes an error. Disk budgets apply. A write or close error can leave a partial new file. |
| `fs.open_ro` / `fs.pread` / `fs.fsize` / `fs.close` | `(str) -> !i32`, `(i32, u64, []mut u8) -> !usize`, `(i32) -> !u64`, `(i32) -> void` | `/fs:ro` (`KD4201`) | Durable FD read/stat/close (4,096 B stack path, zero malloc) |
| `fs.open_append` / `fs.open_rw` / `fs.pwrite` / `fs.append` / `fs.fsync` / `fs.truncate` / `fs.rename` / `fs.sync_dir` / `fs.mkdir_all` | `(str) -> !i32`, `(i32, u64, []u8) -> !usize`, `(i32, []u8) -> !usize`, `(i32) -> !void`, `(i32, u64) -> !void`, `(str, str) -> !void`, `(str) -> !void` | `/fs:rw` (`KD4201`) | Atomic crash-safe FD/WAL primitives (`KD7012` warns on unbudgeted `pwrite`/`append`) |
| `net.listen` / `net.dial` / `net.accept` / `net.accept_timeout` | `(str) -> !i32`, `(i32) -> !i32`, `(i32, u32) -> !i32` | `/net/tcp:rw` (`KD4201`) | Non-blocking, fiber-aware cooperative TCP sockets (`TCP_NODELAY`, `O_NONBLOCK`) |
| `net.read` / `net.read_timeout` | `(i32, []mut u8) -> !usize`, `(i32, []mut u8, u32) -> !usize` | `/net/tcp:ro` (`KD4201`) | Cooperative `POLLIN` wait; `Ok(0)` on EOF, `Err(110)` on timeout |
| `net.write` | `(i32, []u8) -> !usize` | `/net/tcp:wo` (`KD4201`) | Full write-all loop with `MSG_NOSIGNAL` / `SO_NOSIGPIPE` |
| `net.dial_timeout` | `(str, u32) -> !i32` | `/net/tcp:rw` | Nonblocking connect with a millisecond timeout |
| `net.write_timeout` | `(i32, []u8, u32) -> !usize` | `/net/tcp:wo` | The deadline covers the entire write. A timeout can follow a partial send. |
| `net.shutdown` | `(i32, i32) -> !i32` | `/net/tcp:rw` | Stop reads (0), writes (1), or both (2). The caller still owns the descriptor. |
| `net.peer_addr` | `(i32, []mut u8) -> !usize` | `/net/tcp:stat` | Returns the address length in bytes, excluding the optional NUL. |
| `net.udp_bind` | `(str) -> !i32` | `/net/udp:rw` | Nonblocking datagram socket |
| `net.udp_send_to` | `(i32, str, []u8) -> !usize` | `/net/udp:wo` | Send one datagram |
| `net.udp_recv_from` | `(i32, []mut u8, []mut u8, u32) -> !usize` | `/net/udp:ro` | Returns payload bytes copied. The second buffer receives a NUL-terminated sender address. |
| `net.poll` | `([]i32, []u16, []mut u16, u32) -> !usize` | `/net:stat` | POSIX event masks, up to 256 descriptors per call. Returns a ready count or zero on timeout. |
| `net.local_port` / `net.close` | `(i32) -> !u16`, `(i32) -> void` | `/net/tcp:stat` (any `/net/tcp` cap) | `getsockname` host-order port and safe FD close |
| `io.read_stdin` | `(a: arena) -> []u8` | Pure | Reads fd 0 into remaining bump arena capacity (`KD3002` on escape) |
| `clock.mono_ns` / `clock.wall_ns` | `() -> Duration`, `() -> i64` | `/clock:ro` (`KD4201`) | `CLOCK_MONOTONIC` / `CLOCK_REALTIME` |
| `rand.fill` | `([]mut u8) -> !usize` | `/rand:ro` | Fill the entire destination from the OS random source. Discard the buffer on error. |
| `rand.u64` | `() -> u64` | `/rand:ro` (`KD4201`) | Linux x86-64 `SYS_getrandom` with `/dev/urandom` fallback |
| `str.slice` / `str.split_line` | `(s, start, end) -> str`, `(s, off) -> str` | Pure | Clamped zero-copy views (`\r\n`/`\n`/EOF) |
| `str.from_bytes` / `s.bytes()` | `([]u8) -> str`, `() -> []u8` | Pure | Zero-copy conversion preserving `ArenaDepth` (`b.as_str()` alias on `[]u8`) |
| `println` / `print` / `eprintln` / `eprint` | `("{path}: {lines}", ...)` or `("{}", args...)` | Capability-scoped (`stdout`/`stderr`) or debug-exempt | Zero-alloc compile-time `{expr}` interpolation & `{}` formatting (`{{`/`}}` escapes, `0` malloc); bare calls without `/io/stdout:wo` or `/io/stderr:wo` are debug-exempt and elided in release builds and `@realtime` functions |
| `format` | `(out: []mut u8, "{name}-{id:04}", args...) -> ?str` | Pure | Writes the text into `out`, with the fields and formats of `println`. The result is the written part of `out`, or `none` if the text does not fit. No heap memory. A function `format` that the package declares is called instead |
| `panic` | `("no route to {name}", args...)` | Pure | Writes `file:line: panic: text` to fd 2 and ends the program with status 70. The code after the call is dead |
| `assert` | `(cond)` or `(cond, "{n} of 4 rows", args...)` | Pure | If `cond` is false, writes `file:line: assertion failed: text` to fd 2 and ends the program with status 70. Without a text it writes the condition. The fields run only if `cond` is false |
| `log.debug` / `log.info` / `log.warn` / `log.error` | `("{msg}", ...)` or `("{}", args...)` | Zero capability contagion (`stderr`) | Zero-alloc diagnostic sink to fd 2 with `[DEBUG] `/`[INFO] `/`[WARN] `/`[ERROR] ` prefix; compile-time filtered by `--log-level=off\|error\|warn\|info\|debug` (default `info` in release, `debug` with `--debug`/`-g` or `kuda test`); always elided inside `@realtime` functions |

Socket addresses use numeric IPv4 or bracketed IPv6 with a decimal port, such as `127.0.0.1:80` or `[::1]:80`. Bind port zero to request an ephemeral port. Use a 64-byte address buffer and pass only the returned bytes back to a dial or send call. Timeouts use milliseconds. Socket operations and `rand.fill` are forbidden in realtime functions. Freestanding C23 and WASM32 return error 95 for these operations without a host implementation.

For `net.poll`, supply one event mask per descriptor and room for at least that many outputs. On Linux, use 1 for readable and 4 for writable. The output can also contain error or hangup bits. A fiber yields between readiness checks. Other fibers must keep the polled descriptors open until the wait returns.

### Byte buffers and web protocols

- `std.text` encoders and formatters such as `EncodeBase64` and `FormatU64` write to the start of a caller buffer and return the part they wrote, or `none`. The decoders `FromBase64`, `FromBase64Url`, `FromUrl` and `FromForm` return the part they wrote, or fail with `CodecErr.Truncated`, `CodecErr.BadByte(offset)` or `CodecErr.Short`. `Put` and `Byte` return the next byte offset or `text.Bad()` on failure, so a chain of them needs one test at the end. Discard partial output on failure. Standard Base64 uses padding. Base64url omits padding. `FromUrl` preserves literal plus signs and `FromForm` treats them as spaces.
- `std.crypto` exposes streaming and one-shot SHA-1 for the WebSocket handshake. Use `HmacSha256` for authentication. `ConstTimeEq` treats lengths as public and visits every byte of equal-length inputs.
- `x.web.Parse` returns a message with offsets into the supplied HTTP/1.1 bytes. State 0 needs more input, 1 consumes `used` bytes and −1 signals an error. Pass true for a response to HEAD. Call `ParseEOF` on connection close. `Unchunk` accepts the body starting at `body`. `Status`, `Security`, `Cookie`, `Body` and `Chunk` compose responses in caller-owned storage.
- `WsEncode` and `WsDecode` handle complete unfragmented frames. Clients supply a fresh four-byte mask from `rand.fill` for each frame. Servers pass an empty mask and require masked input. `SseNext` uses a cursor over a growing buffer. Keep the input and output storage across calls.
- `GsxmBegin` writes a 24-byte version 1 mailbox header followed by the island name and patch count. Add patches with `GsxmAppend` and submit the batch once. Read with `GsxmOpen` and `GsxmNext` until the latter returns 0. Reject −1.
- `SignSession` and `SignCsrf` take a key of at least 32 bytes, a 16-byte session ID and an exclusive expiry in UTC Unix seconds. Each produces a 76-byte token. `OpenSession` verifies the signature and expiry. `VerifyCsrf` also checks the session ID. The tokens authenticate their contents without encrypting them.

Verified in `emit/c23/os_io_test.go` (`17/17` `-race` PASS): **`11,712 B` static ELF**, `allocates: null`, `-O0 == -O3` (`61 B` stdout). `frontend/sema.go` also allows direct `Result` forwarding (`return fs.write_file(p, data)` inside `!usize`).

For multi-platform builds (`ftlc`, `zig cc`, `clang`, `gcc`, plus 9-target zero-C `emit/portable/`), `par` data-race freedom (`KD3007`), `@budget` (`KD3006` + fail-closed `err=28` disk caps), lock-free `atomic.*`, `cancel.*`, `alt` `timeout(dur)`, zero-copy `fs.mmap_ro`, `os.cpu_count()`, `mem.rss_bytes()`, and deadlock/budget verification (`verify/concurrency.go`), see [`MULTIPLATFORM_AND_CONCURRENCY.md`](MULTIPLATFORM_AND_CONCURRENCY.md) and `examples/concurrent_pipeline.kd`.

### 5.5 First-Class State Machine Primitives (`@fsm`, `@transition`, `verify/fsm.go`)

Kuda `enum` declarations support declarative finite-state machines with zero grammar changes (`grammar/kuda.bin` parses `@fsm(...)` and `@transition(...)` natively):

```kuda
@fsm(initial = Idle, terminal = "Committed | Aborted")
@transition("Idle -> Preparing", "Preparing -> Committed | Aborted", "Aborted -> Idle")
enum TxState : u8 {
    Idle = 0,
    Preparing = 1,
    Committed = 2,
    Aborted = 3,
}
```

- **Static Soundness Diagnostics (`frontend/fsm.go`, `KD2701`–`KD2703`)**: `KD2701` (unknown variant, malformed edge, missing/duplicate `initial`), `KD2702` (unreachable state via BFS from `initial`), and `KD2703` (non-terminal dead-end sink). Supports optional `allow_self = true` and multi-source edges (`"A | B -> C | D"`).
- **Zero-Alloc Synthesized Helpers (`frontend/`, `check/`)**: `<E>_initial() -> <E>`, `<E>_state_count() -> u32`, `<E>_is_terminal(s: <E>) -> bool`, `<E>_can_transition(from, to) -> bool`, and `<E>_transition(from, to) -> !<E>` (`Fail(1)` / `EPERM` on illegal edge). Live C23 `TxState` + `ConnState` test: **`896 B` static ELF**, **`allocates: null`**.
- **Canonical Metadata & Formal Verification (`verify/fsm.go`)**: Encodes `fsm(initial=...;terminal=...;edges=...)` on `ir.EnumDef.Derives`. `VerifyFSM`/`VerifyFSMs` checks BFS reachability, dead-end freedom, non-absorbing terminals, Tarjan-SCC livelock trap detection (`TrapSCCs`), and `ExploreModel` + `CheckLiveness` (`FairnessStrong`), exporting TLC-ready `.tla`/`.cfg` (`EmitFSMTLA`), CST-validated Lean 4 `.lean` (`EmitFSMLean`, `0` errors), and Mermaid `stateDiagram-v2` (`EmitFSMMermaid`).

For MLL directory inspection, see the [native compiler guide](NATIVE.md#inspect-a-model-directory).

---

## 6. Scientific Computing, Embedded Modules & Self-Hosting (`stdlib/`, `x/`, `selfhost/`)

Kuda (`δ&`) keeps its runtime libraries as pure-Kuda embedded modules under `stdlib/*.kd` (`16` `std.*` modules) and `x/*.kd` (`7` `x.*` modules) — see [`PACKAGES_AND_STDLIB.md`](PACKAGES_AND_STDLIB.md).

> **Retired Go packages (`v0.12.0`)**: The pre-`v0.12.0` Go packages (`std/sci`, `std/decimal`, `std/gfx3d`, `std/web`, `std/turboquant`, `std/netplay`, `std/task`, `legacy/`, `dsl/arbiter/`, `dsl/eos/`, `devserver/`, `scene3d/`) were removed in the `v0.12.0` Spartan Go cut (`#140`). Full-stack web/HTTP/WS/SSE, `.kdm` serving, KDB, and application-layer Scene3D live in [`https://github.com/odvcencio/shimu`](https://github.com/odvcencio/shimu); DeltaDB lives in [`https://github.com/odvcencio/deltadb`](https://github.com/odvcencio/deltadb).

- **`stdlib/sci.kd` & `x/turboquant.kd`**: Pure-Kuda scientific math, float remainder helpers, and TurboQuant quantization primitives (`L2NormSqF32`, `FwhtInplaceF32`, 2/3/4-bit packing, QJL dot product, ADC scoring), paired with pure-Kuda CUDA PTX generators in `scripts/ptx_*.kd` ([`NATIVE.md`](NATIVE.md#generate-cuda-decode-kernels)).
- **`stdlib/decimal.kd`**: Exact scaled 128-bit fixed-point decimal arithmetic (`Dec128`) with explicit overflow handling.
- **`x/web.kd` & `x/scene3d.kd`**: Pure-Kuda HTTP/1.1, WebSocket, SSE, signed-token, GSXM mailbox, and 3D scene pass/KSCN wire descriptors consumed directly by standalone apps and [`odvcencio/shimu`](https://github.com/odvcencio/shimu).
- **`selfhost/`**: `4,997`-LOC Kuda compiler written in Kuda (`selfhost/compiler.kd`, `170,417 B`) reaching Stage 2 == Stage 3 cryptographic fixed point (see [`SELF_HOSTING.md`](SELF_HOSTING.md)).

---

## 7. Multi-Target Toolchain & CLI (`cmd/kuda`)

[Testing and profiling](PROFILING.md) covers named benchmarks, `@bench`, `@performance`, `@realtime`, coverage, CPU profiles, allocation counters and regression checks. A named benchmark is a private entry. Its optional `&mut Bench` handle supplies the calibrated iteration count `N` and the methods `ResetTimer()`, `StopTimer()` and `Consume(value)`.

```text
.kd Source ──► grammar/kuda.bin (32,572 B, 1,343 states, 359 symbols, GLR=0)
                 │
                 ▼
            frontend/ (sema + uses + @wire layout + 2-tier Sig/Body Merkle)
                 │
                 ▼
            ir.Module (Frozen Typed MIR + Target DCE)
                 ├──► emit/c23       ──► #line C23 ──► ftlc -std=gnu23 -O3 --facts ──► Static ELF / cellrun
                 ├──► emit/native    ──► Direct machine code (8 OS/CPU pairs, zero C/Go SDK)
                 ├──► emit/gopkg     ──► CGO_ENABLED=0 Go pkg (NOSPLIT Plan 9 .s + -race purego twin)
                 ├──► emit/wasm32    ──► Direct freestanding .wasm (+ simd128, 0 WASI/libc/TinyGo)
                 ├──► emit/js        ──► Micro-ES2022 (<1.5 KB nav loader + Plan 9 Fid /dom & /gpu slab)
                 ├──► emit/ptx       ──► CUDA PTX kernels
                 └──► emit/c23parser ──► Stage-2 zero-alloc C23 batch CST parser (100% ccore parity)
```

| Command | Action |
|---|---|
| `kuda new <name> [--template=cli\|cell\|web\|sci\|scene3d]` / `kuda init` | Scaffolds flat Go-style `kuda.toml`, `main.kd` (`app.kdm` for `web`), and `.gitignore` (see [`PACKAGES_AND_STDLIB.md`](PACKAGES_AND_STDLIB.md)) |
| `kuda doctor [--json]` | Probes `go`, `ftlc`, `zig`, `clang`, `gcc`, `cells` (Landlock/Seccomp), Vulkan, `glslangValidator`, `spirv-val`, `naga`, `node`, `hypha`, embedded `stdlib` and `x`, and available native cross-targets |
| `kuda doc <file-or-dir> [--format=md\|json]` | Emits structured API documentation (doc comments, exported capitalized `func`s, `uses`, `@wire`, `@derive`, `cap`, `verify`) |
| `kuda build [--target=bin\|native\|gopkg\|wasm32\|js\|ptx] [--platform=os/arch\|all] [--cc=auto\|native\|ftlc\|zig\|clang\|gcc\|portable] [--attest] [-o out] <path>` | Compiles a `.kd` file, `kuda.toml` package, or `[workspace]` (6 C23 platforms, 8 direct native platforms, or 9 zero-C portable targets, emitting `SHA256SUMS`), verifies `@assert_fact`, writes artifact + `.kdreceipt.json`; `--attest` adds deterministic SLSA v1.0 `.slsa.json` + CycloneDX 1.5 `.cdx.json` (see [`MULTIPLATFORM_AND_CONCURRENCY.md`](MULTIPLATFORM_AND_CONCURRENCY.md), [`NATIVE.md`](NATIVE.md), [`TOOLING_AND_ENTERPRISE.md`](TOOLING_AND_ENTERPRISE.md)) |
| `kuda verify-receipt <artifact> <file.slsa.json> [--sbom <file.cdx.json>] [--json]` | Offline SHA-256 SLSA v1.0 provenance verification, optional CycloneDX 1.5 SBOM check, and auto-detected hardening audit (`AuditBinaryAuto`: `ELF64`, `Mach-O 64`, `PE32+`, `WASM32`, or `JS`) |
| `kuda run <path>` | Compiles native static ELF via `ftlc -O3` and executes immediately |
| `kuda cell-run <file.kd>` | Compiles static ELF and executes inside hardened Tier-1 `cells` namespace/Landlock/Seccomp sandbox |
| `kuda check <dir>` / `kuda test <dir>` | Sub-millisecond `gotreesitter/overlay` Merkle incremental check & reverse-DAG affected-test runner |
| `kuda web-build [--scene3d] [--verify] [-o distDir] <project\|file.kd\|file.kdm>` | Emits freestanding `scene_frame` WASM + ES module bundle (`--scene3d`) or zero-VDOM `.kdm` bundle (`0 B` client JS on static pages, `< 2 KiB` `@island` `.wasm`, Nonce CSP, `sha384-` SRI; `--verify` seals `.kdmproof.json`; for live HTTP/SSE serving see [`odvcencio/shimu`](https://github.com/odvcencio/shimu); see [`WEB_AND_GFX3D.md`](WEB_AND_GFX3D.md), [`KUDA_MARKUP.md`](KUDA_MARKUP.md)) |
| `kuda verify [--emit-tla <dir>] [--emit-lean <dir>] <file.kd\|file.kdm>` | Runs Tier 1 static contracts + `rfork` attenuation + `VerifyConcurrency` deadlock + `VerifyResourceBudgets` + `VerifyFSMs` + Tier 2 `memfs`/`simclock` model checker (`.kd`), or `.kdm` reactive DAG (`KD6007`) + BFS safety + Tarjan-SCC `FairnessWeak` liveness (`KD6008`) + TLA+/Lean 4 export + `.kdmproof.json` (see [`VERIFICATION.md`](VERIFICATION.md), [`KUDA_MARKUP.md`](KUDA_MARKUP.md), [`MULTIPLATFORM_AND_CONCURRENCY.md`](MULTIPLATFORM_AND_CONCURRENCY.md)) |
| `kudac mll-dir < model.mll` | Lists the MLL section directory as JSON from a bounded prefix on standard input. The payload is unverified. |
| `kuda fmt [-w] [-l] [--check] [--stdout] [path\|dir\|./...\|-]` / `kuda explain <file.kd>` | Zero-knob canonical formatter (defaults to `.` in-place; single file prints stdout; preserves `#!` shebangs and comments); transparent `@derive`, `@wire` byte-offset, and sandbox-policy expansion |
| `kuda explain-error <KDxxxx>` (`--all`, `--json`) | Prints machine-readable `KDxxxx` diagnostic docs, valid good/bad examples, and remediation (**`156`** catalog entries; see [`TOOLING_AND_ENTERPRISE.md`](TOOLING_AND_ENTERPRISE.md)) |
| `kuda lsp` | Blob-driven LSP 3.17 server (`.kd` + `.kdm` live `KD6007`/`KD6008` proof squiggles & hover, `editors/{vscode,neovim,zed}`) |
| `kuda mcp [--workspace <dir>]` | Zero-dep MCP `2025-03-26` JSON-RPC 2.0 stdio server (newline & `Content-Length`, **21 tools** incl. `kuda_api`, `kuda_doc`, `kuda_fmt`, `kuda_audit`, `kuda_miri`, `kuda_abi`, `kuda_fix`, `kuda_lint`, `kuda_kdm_verify`, `kuda_k8s_emit`, and `kuda_benchmark`, **28 resources** including `16` `kuda://stdlib/*`, `7` `kuda://x/*`, `kuda://api`, `kuda://api/sugar`, `kuda://api/fmt`, `kuda://diagnostics`, and `kuda://spec`, **3 prompts**; see [`TOOLING_AND_ENTERPRISE.md`](TOOLING_AND_ENTERPRISE.md)) |

*(Note: `kuda dev`, `kuda serve`, `kuda scene-render`, `kuda arb`, `kuda eos`, and `kuda port` were removed in `v0.12.0` `#140`. `kuda acid`, `kuda bootstrap`, `kuda emit-c23-parser`, `kuda eval`, `kuda highlight`, `kuda k8s`, `kuda md`, `kuda pprof`, `kuda resume` and `kuda task` ended with the Go-based compiler: `v0.15.1` is the last release that has them.)*

---

## 8. Canonical Language Tour (`GLR=0` Verified)

```kuda
#!/usr/bin/env -S kuda run
pkg demo.tour

import (
    sys.plan9.{open, write, clunk}
    std.testing.{memfs, simclock}
    std.core
)

const (
    QidWireSize = 13
    BeatOpcode  = 1
)

@soa
struct ParticleBatch {
    x: f32
    y: f32
    vx: f32
    vy: f32
}

@wire(size=13, align=1)
@derive(Eq, Wire)
struct P9Qid {
    qtype:   u8
    version: u32le = 1
    path:    u64le
}

enum Opcode : u8 {
    Handshake(1)
    Ping(2)
    Patches(3)
}

func OpcodeIsMutation(op: Opcode) -> bool {
    match op {
        .Patches => true,
        .Handshake | .Ping => false,
    }
}

@assert_fact(allocates == none)
func EmitHeartbeat(seq: u64) -> !usize uses /fs/wal:rw, /clock:ro {
    guard @sizeof(P9Qid) == QidWireSize else {
        fail 22
    }
    arena scratch(16KiB) {
        let qid = P9Qid.{ qtype: 0x00, version: 1, path: seq as u64le }
        var fd = open("/fs/wal/beat.bin", BeatOpcode)?
        defer clunk(fd)
        return write(&mut fd, scratch.bytes_of(qid), 0)
    }
}

func FanoutSum(ch_a: chan<u64>, ch_b: chan<u64>) -> u64 {
    var total: u64
    par {
        ch_a <- 21
        ch_b <- 21
    }
    alt {
        v := <-ch_a => { total += v; },
        v := <-ch_b => { total += v; },
        _ => {},
    }
    return total
}

func CountNewlines(s: str) -> u64 {
    let raw = s.bytes()
    var lines: u64
    for i, b in raw {
        if b == 10 && i < raw.len {
            lines += 1
        }
    }
    return lines
}

func main() ! uses /fs:ro, /io/stdout:wo {
    let (
        fallback: ?i64 = str.parse_i64("42")
        banner = """
            kuda tour
            status="ready"
            """
    )
    let n = core.ClampI64(fallback ?? 0, 0, 100)
    println("{banner} seq={n}")
}

verify "hermetic_wal_heartbeat" (seed: u64) {
    rfork(0) {
        mount(memfs.faulty(seed), "/fs/wal", 0)
        mount(simclock.virtual(10ms), "/clock", 0)
        let n = EmitHeartbeat(1)?
        assert(n == 13)
    }
}
```

### Native component rendering and browser islands

Inside a package with a `kuda.toml` manifest, `kuda build`, `kuda check` and
`kuda run` resolve a `.kd` file in the context of its directory. This includes
sibling files, local imports and manifest capability checks. A missing source
path remains an error. A source outside a project keeps standalone behavior.

Use `kuda build --emit-kd -o views.kd views.kdm` to compile a checked markup
file to Kuda source. Each component becomes a `RenderName` function. Pass a
mutable output slice, CSRF token bytes, trusted default slot markup and the
declared props in source order. The result is the byte count or `text.Bad()`.
Discard partial output on error. Interpolated strings and dynamic attributes
are escaped. The default slot accepts already rendered markup. Pass untrusted
text through an interpolation instead. `StylesForName()` returns the checked
CSS for the whole source file, including nested components. Include it once
per file. Provide concrete prop types, including typed slices for loops.
The generated source uses `std.text` and `x.web` and compiles with the C23
backend. A file with local typed declarations can match enum payloads.

Generate the standalone browser module with
`kuda build --target=js --browser-runtime -o dist/boot.js`. Load it from
a module script with `data-shimu-boot`. It instantiates one `/client.wasm` with
zero imports. The application exports memory and two functions.

| Export | Arguments | Result |
| --- | --- | --- |
| `shimu_event` | mutable state, i32 event kind, input bytes, mutable output | GSXM byte count, or zero for no patch |
| `scene_frame` | mutable state, KSCN packet, mutable output | KGPU v2 byte count, or zero to skip |

Each slice packs its pointer in the low 32 bits and byte count in the high
32 bits. The bridge reserves 8 KiB of shared state, 56 KiB of input, 64 KiB
for patches and 128 KiB for frames. The first 2 KiB of state belongs to the
scene encoder. Event kinds 0 through 3 represent mount, delegated control,
WebSocket text and SSE presence. WebSocket binary messages and Base64 SSE
scene events carry KSCN. An empty packet requests a local transform update.

A shared GSXM mailbox uses a `$name` island ID and the ordinary 24-byte
header. Each operation begins its path with a subscriber element ID. The
element must declare `data-shimu-island` and a matching `data-shimu-signal`.
The runtime validates a mailbox before applying text, safe attribute or
value changes. Partial navigations replace the title, marked metadata
and main region. Mark an element with `data-shimu-key` to retain it across
compatible pages. `data-shimu-native` leaves navigation or submission to the
browser. Use `data-shimu-prefetch` only for read-only, non-personal links.
