# Idiomatic Kuda Guide

How to write Kuda that reads like the compiler and the libraries in this repository. It is for people and coding agents who write `.kd` files here or in their own packages.

The guide is inside the compiler, so it works offline. For package layout, testing, verification, capabilities, and release checks, see the companion [Kuda Style Guide](KUDA_STYLE_GUIDE.md) (`kuda style`).

```sh
kuda idioms            # the whole guide
kuda idioms guard      # the first section whose heading contains "guard"
kuda style             # project-level style guide
```

`kuda api` prints short topics on the language, and `kuda explain-error KD3203` explains one diagnostic. [`SPEC.md`](SPEC.md) has the full rules.

The samples are parts of files. To build one, put a line such as `pkg sample` in front of it.

## 1. Group and name constants

Put related constants in one `const (...)` block. Give a name to every byte value and every limit; Kuda has no character literal, so `47` alone tells a reader nothing.

```kuda
const (
    ByteNewline: u8 = 10
    ByteSlash: u8 = 47
)

func slashes(path: str) -> usize {
    var count: usize
    for b in path {
        if b == ByteSlash {
            count += 1
        }
    }
    return count
}
```

Write sizes and durations with a unit, and give the constant its unit type. Write a fixed table as an array constant, not as a function that fills an array.

```kuda
const (
    BlockSize: Bytes = 4KiB
    RetryDelay: Duration = 10ms
)

const DaysInMonth: [12]u8 = [31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31]
```

A constant below zero needs a type: `const Low: i64 = -3` (`KD2004`).

## 2. `guard` first, then the work

Check preconditions and errors at the top with `guard`, so the main path stays at one level of indentation. End the body with `return`, `fail`, `continue` or `break`; the compiler does not check that you do.

```kuda
func fileSize(path: str) -> !u64 uses /fs:ro {
    let file = fs.open_ro(path)?
    defer fs.close(file)
    let size = fs.fsize(file)?
    guard size > 0 else {
        fail 22
    }
    return size
}
```

- Put `defer` on the line after the call that acquires the resource.
- Use `errdefer` for a clean-up that must run only when the function fails.
- A `guard` on an index also removes the bounds check behind it. `kuda build --proof-opt=count` prints how many checks were removed.

## 3. Enums, `match` and named errors

Use an enum for a fixed set of cases, and `match` to handle them. Name each case instead of writing `_`: when someone adds a case, the compiler then reports every `match` that misses it (`KD2301`).

```kuda
enum Access : u8 {
    Read,
    Write,
    Append,
}

func canWrite(access: Access) -> bool {
    return match access {
        .Read => false,
        .Write | .Append => true,
    }
}
```

Give a function its own error enum when callers need to tell failures apart. Return `!T` when the error is an operating-system number.

```kuda
enum PortErr {
    Empty,
    NotDigit,
    TooLarge,
}

func parsePort(text: str) -> u16 ! PortErr {
    guard text.len > 0 else {
        fail PortErr.Empty
    }
    var port: u32
    for b in text {
        guard b >= 48 && b <= 57 else {
            fail PortErr.NotDigit
        }
        port = port * 10 + (b - 48) as u32
        guard port <= 65535 else {
            fail PortErr.TooLarge
        }
    }
    return port as u16
}
```

Pass an error on with `?`. Take a default with `??` or `unwrap_or`. Do not return `-1` or `0` to mean "failed".

When a value is one of several things with different data, give each variant its data instead of a struct with a `kind` and the fields of every kind. The compiler then refuses a read of data that the kind does not have. `stdlib/toml.kd` does this for numbers:

```kuda
enum Number {
    Integer(i64),
    Real(f64),
}

func wholeNumber(value: Number) -> ?i64 {
    return match value {
        .Integer(n) => some(n),
        .Real(_) => none,
    }
}
```

## 4. Loops and updates

Use `for x in xs` for elements, `for i, x in xs` when you also need the index, and `for i in 0..n` for a count. Update with `+=`, `-=`, `|=` and the other compound operators.

```kuda
func energy(xs: []f32) -> f32 {
    var total: f32
    for x in xs {
        total += x * x
    }
    return total
}
```

Keep `while` for loops whose step is irregular, such as a stride that doubles.

When only one step of a loop differs from call to call, take that step as a function. The caller writes it as a closure:

```kuda
import std.sort

struct Entry {
    name: str,
    size: u64,
}

func largestFirst(mut entries: []mut Entry) {
    sort.SortWith(entries, |a: &Entry, b: &Entry| a.size > b.size)
}
```

Give such a parameter the type `&func(...)`, not `func(...)`. Then the closure can use the variables around it.

For a zero-argument callback, write `|| expr`:

```kuda
func runThunk(cb: &func() -> bool) -> bool {
    return cb()
}

func alwaysReady() -> bool {
    return runThunk(|| true)
}
```

## 5. Types and literals

- Leave the suffix off a literal when the context gives the type: `var limit: u64 = 64`, not `64u64`.
- A literal without a context is `i64`. Above the `i64` maximum it needs a type or a `u64` suffix (`KD2004`).
- Write `as` where a value gets narrower. The compiler refuses a silent narrowing (`KD2402`).
- Use `let` for a value that never changes, and `var` only when you assign to it again.
- `let x: T` and `var x: T` start at zero. Do not write `= 0` for them.

Return two values that belong together as a tuple. Use a struct when there are more, or when a reader could mix them up.

```kuda
func extremes(xs: []i64) -> ?(i64, i64) {
    guard xs.len > 0 else {
        return none
    }
    var low = xs[0]
    var high = xs[0]
    for x in xs {
        low = min(low, x)
        high = max(high, x)
    }
    return some((low, high))
}
```

The caller takes it apart: `let (low, high) = extremes(xs) ?? (0, 0)`.

## 6. Ask for the smallest capability

A capability is a path and a mode after `uses`. Give each function the weakest mode that works: `/fs:ro` to read files, `/io/stderr:wo` to print errors, `/window:rw` or `/window:ctl` for native windows, and `/gpu:rw` or `/gpu:ctl` for GPU dispatch and control. Functions that only compute need no `uses` clause; most of `stdlib/` has none.

The compiler enforces `uses` rows on every non-hidden function (exported or private) and callback, not only `main` (`#715`), and stops with `KD4201` when any direct or transitive entry is missing. Mark low-level wrappers `@audited_unsafe` to encapsulate `/unsafe/*` rights cleanly. [`SPEC.md`](SPEC.md#41-paths-and-modes) has the rule.

Keep the `allow` list in `kuda.toml` as short as possible. The compiler enforces `KD4202` transitively across the packages your program imports—including manifest-only checks via `kuda check kuda.toml` and `kuda audit`—so you do not need to widen `allow` for an unimported sibling package.

For OS-enforced confinement on Linux, combine `--seal` with `kuda cell-run` (or `std.cell.Spawn` / `VerifySeal`). On macOS arm64 and Windows amd64, use `std.cell.SpawnPinned` with `@embed_bytes` to verify and launch pinned workers inside `sandbox-exec` or AppContainer sandboxes.

To ship a file inside the program, embed it instead of opening it at run time:

```sh
kuda build --embed page=page.html -o server server.kd
```

The program reads it with `@embed_bytes("page")` or `@embed_str("page")`, and needs no `/fs` capability.

## 7. Memory and `@realtime`

Let the caller own the memory. Take an output slice and return the part that you filled.

```kuda
func upper(text: []u8, mut out: []mut u8) -> []u8 {
    guard out.len >= text.len else {
        return out[0..0]
    }
    for i, b in text {
        out[i] = if b >= 97 && b <= 122 {
            b - 32
        } else {
            b
        }
    }
    return out[0..text.len]
}
```

Build a text the same way. `format` writes into the caller's buffer and gives `none` when the text does not fit:

```kuda
func logName(mut out: []mut u8, host: str, day: u32) -> ?str {
    return format(out, "{host}-{day:03}.log")
}
```

Do not return a slice of a local array. The compiler refuses it (`KD3002`), also when the slice goes through another name, a struct or a call.

When the size is known only at run time, use an `arena name(size) { ... }` block. Everything in it is released at the end of the block.

Mark code with a deadline `@realtime`. The compiler then refuses, in that function and everything it calls:

- recursion, and a stack frame larger than `max_stack` (`KD8003`);
- arenas, channels, `par`, `alt`, `os.exit`, prints, file calls and calls through a function value (`KD3405`);
- `--pprof` and `--instrument` builds (`KD3402`).

## 8. Fail loudly

Never drop bytes, cut output short or leave a broken file without saying so.

The compiler refuses a call that drops the result of a fallible function in the same package (`KD3203`). It does not refuse that for a method that you wrote, a function of another package or a runtime call such as `fs.write_file`, so check those results yourself. This function removes its partial file when a step fails:

```kuda
func save(path: str, partial: str, data: []u8) -> !void uses /fs:rw {
    errdefer fs.unlink(partial)
    fs.write_file(partial, data)?
    fs.rename(partial, path)?
}
```

- When a fixed buffer fills up, record it and refuse to write the result. `kudac/standalone/runtime/pprof.kd` does this with `pprofOverflow`.
- Compare against the space that is left. `start + size <= limit` wraps around for a large `size`; `size <= limit - start` does not, once you know that `start <= limit`.

## 9. Imports, rich `match`, and explicit references

- Use selective imports or aliases to keep call sites concise and explicit:

```kuda
import std.math.{min, max}
import std.text as txt

func clampLen(s: str, lo: i64, hi: i64) -> i64 {
    return min(hi, max(lo, txt.Trim(s).len as i64))
}
```

- `match` lowers to flat sequential dispatch (constant nesting depth even for 24+ arms), so prefer a single `match` over long `else if` ladders. Negative literals, OR-patterns, struct-variant field patterns, and arm guards all compose cleanly:

```kuda
enum Packet {
    Ping,
    Data { kind: u8, len: usize },
    Code(i64),
}

func classifyPacket(p: Packet) -> i32 {
    return match p {
        .Ping => 0,
        .Code(-1) => -1,
        .Data { kind: 1, len: n } if n <= 64 => 1,
        .Data { kind: 2, len: _ } | .Data { kind: 3, len: _ } => 2,
        .Data { kind: _, len: _ } | .Code(_) => 3,
    }
}
```

- Dereference `&T` and `&mut T` references explicitly with `*p` in arithmetic and comparisons (never rely on implicit auto-deref for operators).

## 10. `@constant_time` crypto, receipts, and proof discipline

Mark secret-handling routines `@constant_time` and keep both the function and every callee it invokes (including single-return wrapper functions) free of:

- secret-dependent branches (`if`, `match`, early `guard` returns);
- variable-divisor `/` or `%` (constant compile-time divisors lower to branchless magic multiplies, which stay constant-time);
- secret-dependent array indexing and indirect calls.

Avoid smuggling secret writes through local mutable-memory aliases (`&mut v`, `&mut buf[0]`, `&mut s.x`, slice aliases, or parenthesized deref writes `(*q).x`); the compiler tracks those aliases during `@constant_time` verification and records `ct_scope` in `--facts` output. When clearing sensitive stack frames after signing or key generation, verify the enlarged frame still fits caller `@budget(stack = ...)` ceilings (`KD8003`).

For release provenance and proof gating:

- Run `kuda verify --strict` (`#712`) to fail closed (exit `1`) on any `UNPROVEN` obligation, including locked `kuda.toml` projects; add `--json` for seal-compatible `"status":"FAIL"`/`"PROVED"` JSON. (MCP `kuda_verify` reports `contracts` entries for `div_non_zero` and `slice_bounds`, but omits top-level `"status"` and returns `ok: true` / `isError: false` even for `UNPROVEN` findings.)
- Build with `--seal=strict --facts --proof=<verdict.json> --sign-key=<keyfile>` to emit an ML-DSA-65 signed `.kuda.seal` receipt bound to `<output>.facts.json` and `<output>.proof.json` (4-file atomic staging).
- Verify with `kuda verify-receipt --require-signed --pubkey "$TRUSTED_PK" --require-facts --require-proof <binary>` (which checks `/proc/self/fd` device/inode identity to prevent swap races).
- For cryptographic regressions, `scripts/test_kudac_wycheproof.kd` runs the vendored `C2SP/wycheproof` corpus (`1,977 / 1,977` PASS) and `scripts/test_kudac_crypto_diff.kd` runs the OpenSSL 3.0.13 differential oracle (`168 / 168` PASS; skips with exit `0` when `/usr/bin/openssl` is absent). See [`CRYPTO_VERIFICATION.md`](CRYPTO_VERIFICATION.md).
- For external SAT proofs, stream certificates through a fail-closed, rollback-on-error checker such as `examples/lrat` (`--stats` reports peak RSS, clause counts, and consumed bytes; `bench/flagship` computes streaming throughput separately).

## 11. Zero-alloc proofs, SIMD, scientific & graphics idioms

- Assert zero heap/arena allocation on hot paths with `@assert_fact(allocates == none)` and inspect whole-binary costs, `vectors`, and `mir_fallback` reasons with `kuda build --facts` (confirming no hot loop silently fell back to direct emission).
- Use explicit SIMD vectors (`Vec<f32, 4>`, `Vec<f64, 2>`, `Vec<i32, 4>`, `Vec<u32, 4>`) and counted loops (`for i in 0..n`) with contiguous slices and upfront `guard` bounds checks so MIR eliminates bounds checks and auto-vectorizes across all three SIMD targets: `amd64` (`SSE2`/`AVX2`+`FMA`), `arm64` (`NEON`), and `wasm32` (`simd128`, `#631`).
- Use `@kernel` on pure pointwise compute functions for portable `--target=ptx|wgsl|metal|spirv` emission (`#668`, `#714`), and `@grad` with `@grad_of`/`@value_and_grad` (`f32`/`f64`, arity `1..8`, `@realtime(alloc = 0)`, `KD2602`, `#670`) for zero-alloc reverse-mode SSA autodiff on MIR.
- Use `kuda build --jobs=<N>` / `KUDA_JOBS=<N>` for parallel MIR codegen (`#675`, `#718`, `#726`) with bit-exact 4-target `KDFN1`/`.kfc` per-function caching, and `kuda daemon start` + `--daemon` / `KUDA_DAEMON=1` (`#720`, `#725`) for warm CoW fork-server builds on Linux.
- Write recursive loops in direct tail position (`return f(n - 1, acc + n)`) so MIR rewrites them into zero-frame self-TCO loops (`frame_bytes: 0`).
- Use fused iterator pipelines (`xs[..].filter(...).map(...).sum()`) for single-pass, zero-allocation transforms (up to 16 stages).
- Prefer compile-time constant divisors in hot arithmetic so MIR emits shift/magic-multiply sequences instead of `idiv`.

### MIR-vectorizable loops

Write fixed-trip `for i in 0..2`/`0..4`/`0..8` loops or dynamic strip-mined `for i in 0..n` loops (`amd64` SSE2/AVX2 and `arm64` NEON support `f32`/`f64`/`i32`/`u32` packed lanes and scalar epilogues; `arm64` has native `mul.4s`, while `amd64` integer multiply `vpmulld` requires AVX2; `wasm32` lowers elementwise `[M]f32` loops including `+`, `-`, `*`, `/`, scalar broadcasts, `math.sqrt`, and in-place updates to `simd128`) with these rules:

- Put a dominating bound guard (`guard n <= 64 else { return }`) before a dynamic `0..n` loop and keep arrays disjoint (or update the exact same offset in place). Scalar broadcasts must not alias writes.
- Use `var low = limit; if sum < limit { low = sum }` (ordered pick) when hardware min/max matches your tie and `NaN` semantics (keeping the second operand on ties and `NaN`).
- Avoid flags that force direct emission (`--instrument`, `--tape`, `--pprof`, or `--fast`), and inspect `vectors` and `mir_fallback` in `kuda build --facts` to confirm no loop fell back.

```kuda
var srcA: [64]f32
var srcB: [64]f32
var dstOut: [64]f32

@inline(never)
func clampedAdd(n: usize, limit: f32) {
    guard n <= 64 else {
        return
    }
    for i in 0..n {
        let sum = srcA[i] + srcB[i]
        var low = limit
        if sum < limit {
            low = sum
        }
        dstOut[i] = low
    }
}

@inline(never)
func fixedClamp4() {
    for i in 0..4 {
        let sum = srcA[i] + srcB[i]
        var low = 1.0f32
        if sum < 1.0f32 {
            low = sum
        }
        dstOut[i] = low
    }
}
```

### Outward-rounded intervals, strided views, and `GradTape64`

Use `std.sci` (`stdlib/sci_interval.kd`) for deterministic IEEE-754 enclosures (including certified `IvExp`, `IvLog`, `IvSin`, `IvCos`, `IvPowInt`, and `IvPow` transcendentals, `#713`), checked zero-alloc views, and fixed-capacity reverse-mode AD without mutating CPU rounding modes or allocating on the heap—works identically on native targets and zero-import `--target=wasm32`:

```kuda
import std.sci

func sciDemo() -> !(sci.Interval64, f64, f64) {
    let a = sci.IvRange(1.0, 2.0)
    let b = sci.IvPoint(0.1)
    let sum = sci.IvAdd(a, b)
    let matData: [4]f64 = [1.0, 2.0, 3.0, 4.0]
    let rowView = sci.View2DMakeContig(2, 2)
    let colView = sci.View2DTranspose(rowView)
    let elem = sci.View2DGet(matData[..], colView, 0, 1)?
    var tape: sci.GradTape64
    sci.TapeInit(&mut tape)
    let x = sci.TapeVar(&mut tape, 3.0)
    let y = sci.TapeSqr(&mut tape, x)
    sci.TapeBackward(&mut tape, y)
    return (sum, elem, tape.grad[x])
}
```

### Desktop and browser graphics boundaries

- Keep `/gpu` as a coarse command and buffer boundary (`KD7001`): submit packed `std.gpu` (`KFG4`) frame graphs, `std430` scene buffers, or `std.selena` shaders instead of per-pixel or per-tensor calls in loops.
- For native windows, use `std.window.Open` with `/window:rw` (plus `/gpu:rw` for `gpu.present_spirv`, Linux `--direct-display`, or Metal graphs); always close the window so display/terminal state is restored.
- For interactive WebGPU browser scenes (`--target=browser`), compose with `std.scene`, `std.water`, `std.camera`, and `openPBR` material finishes—keep `x.browser` confined to the browser entry point and destroy caller-managed scenes/fields cleanly.
- Use `std.mtlx` to interchange OpenPBR 1.1.1 materials (including texture maps) with MaterialX 1.39.4 XML using caller-owned buffers.

## 12. Formatting, strict lint, and the policy check

Run formatting, strict lint, lock verification, and the policy check before opening a pull request in this repository. `kuda fmt --check` takes one file. When the file is not in canonical form, it exits with status 1 and names the first line that differs.

```sh
kuda fmt --check stdlib/path.kd
kuda lint --strict stdlib/path.kd
kuda lock --verify
kuda run scripts/check_policy.kd -- origin/main
```

`kuda lint --strict` enforces Watch-Outs `KD7001`, `KD7003`, and `KD7004` (`KD7002` is not yet enforced by strict lint and requires separate review or testing), unused locals `KD7010`, dead branches `KD7011`, one-spelling rules `KD7015` (`x = x + y`), `KD7016` (`module`), `KD7017` (unprinted `{name}`), `KD7018` (`@deprecated`, skipped in same-package `test` blocks), `KD7019` (redundant `var x: T = 0/0.0/false`), and test layout checks `KD7020` (`func main()` in `*_test.kd`) and `KD7021` (`verify` block in `*_test.kd`).

`scripts/check_policy.kd` compares your branch with the given base. It refuses a new `.go` file, a net growth of Go lines, a Makefile and a `.sh` script. Automation belongs in `build.kd` and `scripts/*.kd`.

## Patterns: Prefer vs Avoid

| Topic | Avoid | Prefer |
| --- | --- | --- |
| Byte values | `if path[i] == 47` | `if path[i] == ByteSlash` with a named constant |
| Preconditions | `if file.err == 0 { if size.err == 0 { ... } }` | `guard file.err == 0 else { ... }` |
| Bounds | `start + size <= limit` | `start <= limit && size <= limit - start` |
| Failure | `return -1` | `fail PortErr.Empty` in a function that returns `T ! PortErr` |
| Two results | an out-parameter, or a struct that one function uses | a tuple: `-> (i64, i64)` |
| Cases | `_ => false` over an enum | one arm per case: `.Read => false` |
| Counting | `var i: usize = 0; while i < n { ...; i = i + 1 }` | `for i in 0..n { ... }` |
| Literals | `var total: u64 = 0u64` | `var total: u64` (`KD7019`) |
| Imports | pulling whole module for 2 helpers | `import std.math.{min, max}` or `import std.text as txt` |
| Dispatch | long `else if` chains | flat `match` with negative, OR, struct-field, or guard arms |
| References | `y * p` expecting auto-deref | `y * *p` with explicit dereference |
| Secrets | early `guard` return or `x / y` in `@constant_time` | branchless masks and constant-time callees |
| Hot loops | uncounted `while` with heap scratch | `for i in 0..n` + `@assert_fact(allocates == none)` + `--facts` |
| Zero-arg closures | dummy unused parameter `\|_\| expr` | `\|\| expr` |
| Capability scope | wide `/fs:rw` or `/gpu:ctl` everywhere | weakest mode (`/fs:ro`, `/window:rw`, `/gpu:rw`) + transitive `KD4202` |
| Scientific math | raw float rounding or ad-hoc heap tensors | `std.sci` intervals, checked views, and `GradTape64` (native & `wasm32`) |
| Test files | `func main()` or `verify` in `*_test.kd` | named `test "..."` blocks (`KD7020`) and `verify` in production/`*_verify.kd` (`KD7021`) |
| Zero defaults | `var total: u64 = 0u64` | `var total: u64` (`KD7019`) |
| Output | a global buffer | `mut out: []mut u8` from the caller |
| Capabilities | `/fs:rw` in a function that only reads | `/fs:ro` |
| Text from parts | one call or loop for each part: a digit writer, a `put` helper, `text.FormatU64` and a copy | `format(line[..], "{host}:{port}")`, then `.has_val` or `??` for a buffer that is too small |
| Failed checks | `assert(ok)`, which says nothing about the values | `assert(n == 4, "{n} of 4 rows")`, `panic("{n} is odd")` |
| Functions as arguments | a struct with one method, such as `OrderI64`, for each order | a parameter `less: &func(a: &T, b: &T) -> bool`, and a closure at the call |
| Handlers in a table | a `match` on a name in each dispatcher | a field `run: func([]u8) -> i32 uses /io/stdout:wo` |
| Scripts | `run.sh`, `Makefile` | a `.kd` file that runs with `kuda run` |

Files that show these patterns: `kudac/standalone/embed.kd` (guards and bounds), `stdlib/path.kd` (named errors and output slices), `stdlib/plan9.kd` (`match`), `stdlib/collections.kd` (loops, and `TableEach` with a function as an argument), `stdlib/sort.kd` (`SortWith`), `stdlib/https.kd` and `stdlib/http.kd` (`format`), `scripts/check_policy.kd` (a script). The [compiler manual](../kudac/standalone/README.md#function-values-and-closures) has a table of handlers.

In `kudac/`, and in the library files that the compiler uses, write only forms that the newest release can build, because that release builds the next compiler ([CONTRIBUTING.md](../CONTRIBUTING.md)). `v0.26.0+` is the current baseline: it includes full non-`main` `uses` enforcement (`#715`), `kuda verify --strict` and MCP `contracts` (`#712`), certified `Interval64` transcendentals (`#713`), `C2SP/wycheproof` + OpenSSL 3.0.13 differential crypto tests (`#723`), on-demand bundled stdlib checking (`#719`), 4-target bit-exact `KDFN1`/`.kfc` caching and `--jobs` parallel MIR (`#718`, `#726`), warm CoW `kuda daemon` (`#720`, `#725`), portable `@kernel` (`#668`, `#714`), MIR `@grad` (`#670`), Linux `--wayland-display` (`#722`), and 110/110 release suites across 5/5 green multi-OS CI.
