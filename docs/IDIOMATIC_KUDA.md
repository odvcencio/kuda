# Idiomatic Kuda Guide

A concise, practical standard for humans and coding agents writing pure Kuda (`.kd`). Follow these rules across `kudac/`, `stdlib/`, `x/`, `scripts/`, and downstream packages.

Kuda self-documents offline with no external files or network required: run `kuda idioms`, `kuda api idioms`, `kuda api`, or `kuda explain-error`.

See also: [`SPEC.md`](SPEC.md), [`ARCHITECTURE_INVARIANTS.md`](ARCHITECTURE_INVARIANTS.md), [`NATIVE.md`](NATIVE.md), and [`PACKAGES_AND_STDLIB.md`](PACKAGES_AND_STDLIB.md).

## 1. Grouped `const (...)` Blocks & Named Constants

Group related constants in `const (...)` blocks instead of scattering standalone `const` lines or raw magic numbers. Name ASCII byte values instead of embedding integer codes (`47`, `10`, `61`).

- `kudac/standalone/scan.kd` defines shared ASCII constants (`ByteNewline`, `ByteSlash`, `ByteEqual`, `ByteZero`, ...).
- `kudac/standalone/pprof.kd` groups sizing constants (`PprofRingCap`, `PprofSlotWords`, `PprofSlotBytes`, `PprofHeaderWords`, `PprofLineCap`).
- `scripts/check_policy.kd` groups its local byte constants (`ByteTab`, `ByteLF`, `ByteSlash`, `ByteZero`, `ByteNine`).

```kuda
const (
    ByteNewline: u8 = 10
    ByteSlash: u8 = 47
    ByteEqual: u8 = 61
)
```

Use unit literals where they carry meaning (`4KiB`, `10ms`, `$2.50`) instead of bare integers.

## 2. `guard cond else { ... }` Early Returns

Validate preconditions, bounds, and errors up front with `guard` so the happy path stays flat. The compiler also uses dominating `guard` branches to prove bounds and elide redundant checks.

```kuda
// kudac/standalone/embed.kd
let file = fs.open_ro(path)
guard file.err == 0 else {
    sourceError(path, "cannot open embedded asset")
}
defer fs.close(file.val)
let size = fs.fsize(file.val)
guard size.err == 0 else {
    sourceError(path, "cannot read embedded asset size")
}
guard size.val <= assetBytes.len - start else {
    sourceError(path, "embedded asset exceeds native image limit")
}
```

Use `defer` immediately after acquiring a resource so every early return cleans it up.

## 3. `match` & Named Error Enums

Model finite domains and failure modes with typed enums (`enum OpenMode : u8`, `enum PathErr`) and error unions (`T ! PathErr`). Propagate errors with `?` and fail with named variants rather than raw integers (`0`/`-1`/`9`). When wrapping OS errno codes, name them in an `enum Errno` or grouped `const (...)` block.

```kuda
// stdlib/plan9.kd
func P9ModeAllowsWrite(mode: OpenMode) -> bool {
    return match mode {
        OpenMode.Read => false,
        OpenMode.Write | OpenMode.RdWr | OpenMode.Append => true,
    }
}

// stdlib/path.kd
enum PathErr {
    Short,
    TooDeep,
}

func Normalize(p: []u8, mut out: []mut u8) -> []u8 ! PathErr {
    return front(out, normalize(p, out)?)
}
```

Keep `match` arms exhaustive; prefer explicit variants over catch-all `_ =>` unless intentionally discarding remaining cases.

When a value is one of several things with different data, give each variant its data instead of a struct with a `kind` and the fields of every kind. The compiler then refuses a read of data that the kind does not have.

```kuda
// stdlib/toml.kd
enum Number { Integer(i64), Real(f64) }

func ReadFloat(raw: []u8) -> f64 ! TomlErr {
    return match number(raw)? {
        .Real(x) => x,
        .Integer(_) => {
            fail TomlErr.Syntax
        },
    }
}
```

## 4. `for..in` & Compound Assignment

Use `for i in 0..n` for counted loops and `for x in xs` for slice iteration. Use compound operators (`+=`, `-=`, `|=`, `&=`) for updates.

```kuda
// stdlib/collections.kd
for i in 0..4 {
    total += popcount_u64(bs.words[i])
}

// x/turboquant.kd
var acc: f32 = 0.0f32
for i in 0..v.len {
    let x: f32 = v[i]
    acc += x * x
}
```

Reserve `while` for loops whose index advances irregularly (e.g., skipping `/` runs in `stdlib/path.kd` or doubling stride `h = h + h` in `x/turboquant.kd`).

## 5. Clean Type Inference & Minimal Suffixes

Let inference carry obvious types from context instead of annotating redundant suffixes on every literal:

- Prefer `0`, `1`, `n + 1` over `0usize`, `1u64`, `0i32` when the expected type is already known from the binding, parameter, or return type.
- Append `...u64` only when a literal exceeds `i64::MAX` (`0x7fff_ffff_ffff_ffff`) or when an untyped shift/mask expression would otherwise be ambiguous (e.g., `1u64 << shift` in `stdlib/collections.kd`).
- Use explicit `as` casts at width boundaries; do not rely on silent narrowing.
- Use `let` for bindings that never change and `var` only when mutated. Both `let x: T` and `var x: T` auto-zero-initialize (no `= 0` or `= null` boilerplate for zero values).

## 6. Explicit Plan 9 Capabilities & Least Privilege

Declare the narrowest capability mode each function actually needs (`uses /fs:ro`, `uses /io/stderr:wo`) and keep `kuda.toml` allowlists minimal.

- **Pay-only-for-what-you-use (`KD4202`, ADR-0016 §7):** For `build`, `run`, `test`, `check`, and `verify`, `kudac/standalone/runtime/modules.kd` checks manifest capabilities only on **transitively imported** packages (`cli_seen[id]`). Do not widen a package's allowlist just because an unimported sibling or dependency uses a stronger capability (e.g., `/fs:rw`).
- Prefer `uses /fs:ro` over `/fs:rw`, and pass opaque asset names via `--embed name=path` (`kudac/standalone/embed.kd`) rather than granting general filesystem access.
- Keep pure algorithms (`stdlib/collections.kd`, `x/turboquant.kd`) completely free of `uses` clauses.

## 7. `@realtime`, `arena`, & Zero-Alloc Discipline

Default to fixed-capacity buffers, caller-provided output slices (`mut out: []mut u8`), or scoped `arena` blocks (`arena a(64) { ... }`). Mark hard-deadline entry points with `@realtime` so the compiler verifies the call graph statically:

- `@realtime(max_stack = 4KiB, alloc = 0)` rejects recursion and excessive stack frames (`KD8003`).
- It also rejects arenas, channels, `par`, `alt`, `os.exit`, prints, and capability accesses in its callee graph (`KD3405`).
- Opt-in profiling (`--pprof` / `--instrument=pprof`) is rejected on `@realtime` functions (`KD3402`) and adds zero bytes or overhead when disabled.

## 8. Fail-Closed Error & Overflow Handling

Never silently drop bytes, ignore syscall errors, truncate output, or write corrupt artifacts on failure.

- **Buffer & table overflow:** Track overflow explicitly and abort output instead of emitting partial data. In `kudac/standalone/runtime/pprof.kd`, `pprofOverflow` is set whenever any protobuf, gzip, string-table, or location buffer fills, and `pprofStop()` refuses to write a truncated `.pb.gz`:

  ```kuda
  if pprofOverflow {
      printText(2, "pprof: profile buffer overflow; output not written\n")
      return
  }
  ```

- **File writes:** Check `open` and every `write` return value (including short writes). On write failure, close, unlink any partial file, and report to stderr.
- **Arithmetic bounds:** Check subtraction/addition against capacity *before* computing indices (`guard size.val <= assetBytes.len - start else { ... }` instead of `start + size.val <= assetBytes.len`).
- **Stale metadata:** Never let a rebuild without `--seal` or `--facts` leave stale `.seal.json` / `.facts.json` files behind (ADR-0015 §3).

## 9. Formatting & Spartan Policy Gate

Before opening a PR, run both canonical checks on every change:

```sh
kuda fmt --check <modified-files.kd>
kuda run scripts/check_policy.kd -- origin/main
```

`scripts/check_policy.kd` enforces the Spartan pure-Kuda repository law:

- **0** new `.go` files (and net Go line delta `<= 0`)
- **0** Makefiles (`Makefile`, `makefile`, `GNUmakefile`)
- **0** `.sh` scripts anywhere

Automation lives in `build.kd` and `scripts/*.kd`.

## Patterns: Prefer vs Avoid

| Topic | Avoid | Prefer | Repo Reference |
| --- | --- | --- | --- |
| ASCII bytes | `if arg[n] != 61` / `if p[i] == 47` | `const ( ByteEqual: u8 = 61; ByteSlash: u8 = 47 )` then `arg[n] != ByteEqual` | `kudac/standalone/scan.kd`, `kudac/standalone/embed.kd`, `scripts/check_policy.kd` |
| Preconditions | Deep nested `if file.err == 0 { if size.err == 0 { ... } }` | `guard file.err == 0 else { ... }`, `defer fs.close(file.val)` | `kudac/standalone/embed.kd` |
| Bounds math | `if start + size.val <= cap` (can overflow) | `guard size.val <= assetBytes.len - start else { ... }` | `kudac/standalone/embed.kd` |
| Errors & enums | Magic integers `-1`, `0`, `1` with chained `if/else` | `enum PathErr { Short, TooDeep }`, `-> []u8 ! PathErr`, `fail PathErr.Short`, `match` | `stdlib/path.kd`, `stdlib/plan9.kd` |
| Loops & updates | `var i: usize = 0; while i < 4 { total = total + f(i); i = i + 1 }` | `for i in 0..4 { total += popcount_u64(bs.words[i]) }` | `stdlib/collections.kd`, `x/turboquant.kd` |
| Integer suffixes | `var acc: u64 = 0u64; for i in 0usize..4usize { ... }` | `var total: u64 = 0; for i in 0..4 { ... }` (`u64` suffix only above `i64::MAX` or ambiguous shifts) | `stdlib/collections.kd` |
| Capabilities | Widening `kuda.toml` to `/fs:rw` for an unimported sibling dep | Keep `/fs:ro`; imported-only `KD4202` skips unimported deps | `kudac/standalone/runtime/modules.kd` |
| Output slices | Allocating or using global scratch for pure transforms | Caller buffer `mut out: []mut u8`, return slice or error union | `stdlib/path.kd`, `x/turboquant.kd` |
| Text from parts | One call or loop for each part: a digit writer, a `put` helper, `text.FormatU64` and a copy | `format(line[..], "{host}:{port}")`, then `.has_val` or `??` for a buffer that is too small | `stdlib/https.kd`, `stdlib/http.kd` |
| Failed checks | `assert(ok)` that says nothing about the values | `assert(n == 4, "{n} of 4 rows")`, `panic("{n} is odd")` | `kudac/standalone/README.md` |
| Overflow / I/O | Silently dropping bytes or ignoring short `write()` | Set `pprofOverflow = true`, refuse corrupt output, unlink partial file, print to stderr | `kudac/standalone/runtime/pprof.kd` |
| Functions as arguments | A one-method struct such as `OrderI64` for each order | `less: &func(a: &T, b: &T) -> bool` and a closure at the call. Not inside `kudac/`, which the last release must build | `stdlib/sort.kd` (`SortWith`), `stdlib/collections.kd` (`TableEach`) |
| Handlers in a table | `match` on a name in each dispatcher | A field `run: func([]u8) -> i32 uses /io/stdout:wo` | `kudac/standalone/README.md`, "Function values and closures" |
| Repo scripts | Adding `run.sh`, `Makefile`, or Go helper tools | `kuda run scripts/*.kd`, `build.kd`, verified by `scripts/check_policy.kd` | `scripts/check_policy.kd` |
