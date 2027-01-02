# Go interop and self-hosting

[[toc]]

Kuda itself is 100% pure Kuda — zero Go, zero C, zero Makefiles, and zero shell scripts anywhere in the repository. Two workflows tie Kuda to Go teams and compiler contributors:

1. **`--target=gopkg`** emits plain, zero-cgo Go packages (and optional dual-mode Plan 9 `NOSPLIT` assembly) so existing Go services can adopt numeric Kuda kernels without `CGO_ENABLED=1`.
2. **Self-hosting fixed-point verification** rebuilds Kuda's own compiler across 3–4 isolated stages and proves byte-for-byte reproducibility (`sha256(stage2) == sha256(stage3) == sha256(stage4)`).

## Calling Kuda from Go (`--target=gopkg`)

Save a pure numeric kernel as `vec.kd`:

```kuda no_check
// Library package compiled with: kuda build --target=gopkg vec.kd vec/vec.go
pkg vec

func Dot(a: []f32, b: []f32) -> f32 {
    guard a.len == b.len else {
        return 0.0
    }
    var sum: f32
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

Emit a plain Go source file (note there is no `-o` flag in single-file mode):

```sh
mkdir -p vec
kuda build --target=gopkg vec.kd vec/vec.go
```

Call `vec.Dot` and `vec.Scale` directly from Go with `CGO_ENABLED=0` and zero runtime overhead:

- Go slices map straight onto `[]f32` / `[]mut f32` without copying.
- Add a `//go:generate kuda build --target=gopkg vec.kd vec/vec.go` directive and commit the generated source so downstream Go builders do not even need `kuda` installed.
- The generated file imports at most Go's standard `math` package and works with Go's race detector.

### Type mapping and accepted subset

| Kuda | Generated Go |
| --- | --- |
| `pkg vec` | `package vec` |
| `func Dot`, `func helper` | Preserved name (capitalization controls Go export) |
| `f32`, `f64`, `i32`, `u8`, `bool` | `float32`, `float64`, `int32`, `uint8`, `bool` |
| `usize` | `uint64` |
| `[]f32`, `[]mut f32` | `[]float32` (no copy) |
| `[4]f32` | `[4]float32` |
| Numeric `struct Box` | `type Box struct` with identical field names |
| Plain `enum Kind` | `type Kind int32` with `Kind_Variant` constants (use `Kind.Variant` in `match`) |

Supported constructs include `if`, `for`, `guard`, `match`, fixed arrays, same-file calls, and `math.sqrt`, `abs`, `min`, `max`, `floor`, `ceil`, `round`, `trunc`, and `copysign`. Excluded constructs include `str`, `!T`/`?T`, typed errors, stdlib/host I/O/capabilities, transcendentals (`sin`/`cos`/`exp`/`log`/`pow`/`hypot`/`fma`), single-value pointers (`&mut f64`), endian types (`u32le`), tuples, payload enums, generics, methods, and `par`. Run `kuda check vec.kd` first to catch ordinary type mistakes.

### Dual-mode Go + Plan 9 `NOSPLIT` assembly (`-pkg` / `-o <dir>`)

Pass `-pkg <name> -o <dir>` to emit both pure-Go fallbacks and `NOSPLIT` assembly (still zero-cgo):

```sh
kuda build --target=gopkg -pkg fastscan -o internal/fastscan fastscan.kd
```

The output directory receives:

- `<pkg>_types.go` — enums, structs, and constant tables
- `<pkg>_mir_purego.go` — pure-Go functions prefixed `PureGo*`
- `<pkg>_generic.go` — dispatch to `PureGo*` for other architectures and `-tags purego`
- `<pkg>_amd64.go` / `<pkg>_amd64.s` — amd64 assembly using runtime AVX2/POPCNT detection (falling back to SSE2/scalar)
- `<pkg>_arm64.go` / `<pkg>_arm64.s` — arm64 NEON assembly for five specialized byte-scanning kernels

Export entry points with `@export("snake_name")` (becomes `SnakeName` and `PureGoSnakeName`). Six kernels receive hand-tuned SIMD (`scan_newlines`, `scan_until_any4`, `scan_spaces_ascii`, `scan_ident_ascii`, `scan_ascii_line`, `lr_burst`; on arm64, `lr_burst` calls `PureGoLrBurst`). Any other self-contained integer/slice `@export` function lowers to amd64 assembly if its frame fits in 256 bytes and it avoids calls, floats, structs, globals, and `for..in`.

:::warning
On amd64, emitted Plan 9 assembly does **not** panic on bad indexes or zero divisors: an out-of-bounds index returns `0`, and integer division by zero raises `SIGILL` (uncatchable by `recover`). Validate bounds and divisors in Kuda and run Go test suites with `-tags purego` as well.
:::

## How Kuda builds itself to a fixed point

Kuda's compiler ([`kudac/standalone/`](https://github.com/odvcencio/kuda/tree/main/kudac/standalone) + [`kudac/`](https://github.com/odvcencio/kuda/tree/main/kudac)) is written completely in Kuda. The original retired Stage-0 Go bootstrap compiler is preserved only as an immutable git tag (`bootstrap-go-archive`).

A working `kuda` executable (the **seed**) builds the next compiler from source. When two successive generations built from the same source produce **byte-identical** binaries, the compiler has reached a **fixed point**.

### Quick rebuild (`build.kd`)

```sh
KUDA_BIN="$(command -v kuda)" kuda run build.kd -- build
```

`build.kd` compiles a first and second compiler and installs `dist/kuda` when their bytes match (running a third build if the seed differed from the target checkout).

### Isolated 4-stage fixed-point gate

For compiler or runtime changes, run the isolated verifier or full release packager inside fresh Bubblewrap sandboxes with empty environment and zero network:

```sh
# Isolated 4-stage fixed-point verification on Linux
KUDA_BIN="$(command -v kuda)" kuda run build.kd -- bootstrap

# Full release packager + both linux/amd64 and linux/arm64 (needs qemu-aarch64)
seed="$(command -v kuda)"
"$seed" run scripts/package_selfhost_native.kd -- "$seed" /tmp/kuda-out --both
```

| Stage | Built by | Uses `--bundle`? | Purpose |
| --- | --- | --- | --- |
| 1 | Trusted seed | Yes (`native.libs`) | Produces a compiler compiled from this checkout (bytes may reflect seed codegen) |
| 2 | Stage 1 | Yes (`native.libs`) | Reference binary emitted by this checkout's own codegen |
| 3 | Stage 2 | Yes (`native.libs`) | Must match Stage 2 byte for byte (`sha256(stage2) == sha256(stage3)`) |
| 4 | Stage 3 | No (uses embedded bundle) | Must match Stage 3 byte for byte (`sha256(stage3) == sha256(stage4)`), proving the binary is fully self-contained |

As a negative control, the verifier mutates the version string in a temporary copy and asserts the rebuilt compiler reports the changed string.

### Manual fixed-point check

```sh
libs=kudac/standalone/native.libs
seed="$(command -v kuda)"
mkdir -p dist
env -i "$seed" build --bundle "$libs" -o dist/k1 kudac/standalone
env -i dist/k1 build --bundle "$libs" -o dist/k2 kudac/standalone
env -i dist/k2 build --bundle "$libs" -o dist/k3 kudac/standalone
cmp dist/k2 dist/k3
```

### Cross-compiling the compiler and running suites

Repeat the final build with `--platform=linux/arm64`, `--platform=darwin/arm64`, or `--platform=windows/amd64` (**97.6%** MIR codegen, `#726`). Release `v0.26.0` (`d92f08a8`) passed **110 / 110** release suites and **5 / 5** green live multi-OS CI jobs (`linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64`, and `darwin_tasks & win-bootstrap`). Run all release test suites in parallel via:

```sh
kuda run scripts/run_suites.kd -- /abs/path/to/kuda
```

See [Fast builds & distribution](/docs/fast-builds-and-distribution) for `package_selfhost_native.kd --all-platforms`, `kuda-selfhost-windows-amd64.zip`, Debian `.deb`, Homebrew, WinGet 1.6, and `Dockerfile.scratch`.

:::note
A fixed point proves deterministic self-reproduction, not absence of bugs — a compiler can faithfully reproduce a bug or propagate a compromised seed. Always verify seed provenance and run the behavior suites alongside the SHA-256 check.
:::

See [docs/GO_INTEROP.md](https://github.com/odvcencio/kuda/blob/main/docs/GO_INTEROP.md) and [docs/SELF_HOSTING.md](https://github.com/odvcencio/kuda/blob/main/docs/SELF_HOSTING.md) for full details.
