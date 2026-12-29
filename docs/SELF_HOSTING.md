# Self-Hosting & Cryptographic Fixed Point (`kudac/standalone/` & archived `selfhost/`)

> **Active `v0.16.0+` self-hosting:** The repository is now 100% pure Kuda (zero `.go`, zero Makefiles, zero `.sh`). The active zero-Go self-hosted native compiler lives in [`kudac/standalone/`](../kudac/standalone/README.md) and bootstraps via `scripts/selfhost_native.kd` and `scripts/package_selfhost_native.kd` (also wrapped by `selfhost/run_bootstrap.kd`), verifying `sha256(stage2) == sha256(stage3) == sha256(stage4)`.
>
> Sections 1–4 below record the **historical** Stage-0 Go -> `selfhost/compiler.kd` C23 bootstrap preserved at immutable git tag `bootstrap-go-archive` (`v0.15.1`).

---

## 0. Current Zero-Go Standalone Bootstrap (`kudac/standalone/`)

```sh
KUDA_BIN=/abs/path/to/kuda kuda run selfhost/run_bootstrap.kd -- /tmp/kuda-pkg --both
```

`kudac/standalone/` compiles full Kuda packages directly to `linux/amd64`, `linux/arm64`, and `darwin/arm64` machine code without Go, C, an assembler, or a linker.

---

## 1. Historical Compiler Architecture (`selfhost/compiler.kd`)

`compiler.kd` is a genuine Plan 9-style stdin/stdout filter (`read`/`write` externs, static `.bss` arenas, zero `malloc`) implementing the full four-phase pipeline over the self-hosting subset of Kuda (`pkg`, `const` with compile-time expression folding, physical unit literals `ns`/`us`/`ms`/`s`/`m`/`h`, `B`/`KB`/`MB`/`GB`/`KiB`/`MiB`/`GiB`, `$` money, `struct`, `@wire`, `enum`, `match`, `fn`, `uses`, `@requires(...)` runtime contract guards, `let`/`var`, `defer` LIFO unwinding, lexical `arena name(cap) { ... }` bump allocators, `if`/`else`, `while`/`for`, `return`, `break`/`continue`, arrays/slices/pointers, calls, structs/fields, arithmetic/bitwise/comparison/logical ops, string/char/int literals, `extern`, `println("{}")`, and `assert`):

1. **Lexer** — Tokenizes arbitrary `.kd` source from stdin into a static token arena with line/column spans.
2. **Recursive-Descent Parser** — Builds an indexed AST arena (`Idx`-style integer indices, zero pointers/GC).
3. **Semantic Checker** — Validates types, locals, functions, structs (including `@wire(size=N, align=A)` exact sizes and field defaults), `uses` rows, and reports line-numbered errors on stderr.
4. **Deterministic C23 Emitter** — Emits clean GNU23/C23 (`-std=gnu23 -O3 -Wall -Wextra -Werror`) with zero timestamps, zero pointer-hash iteration order, and dead-field-clean telemetry headers.

---

## 2. Historical Stage 0 -> Stage 3 Fixed-Point Receipts (`ftlc 0.4.23`)

Measured at the `4,214`-LOC milestone via `selfhost.RunBootstrap` / `kuda run selfhost/run_bootstrap.kd` (`0.375 s` total 3-stage bootstrap, `ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --cache=off --facts=...`, **0 warnings**):

| Stage | Driver | Emitted C23 Bytes | C23 Source SHA-256 | Static ELF Bytes | ELF Binary SHA-256 | Emit / Compile Time | `ftlc --facts` Zero-Alloc |
|---|---|---:|---|---:|---|---|---|
| **Stage 1** | Stage 0 (Go `frontend` + `emit/c23`) | `485,766 B` | `1ad62564f91544d731485cfd7b846ebfec3062c7ceae32167aa65b42d3294d13` | `118,208 B` | `fb2111ada0461a7948a808dc67cf2a94780063366d3f642f6bc20876edc2ca11` | `24.645 ms` / `69.449 ms` | **`75 / 75` `allocates: null`** |
| **Stage 2** | `stage1` (self-hosted Kuda) | **`253,095 B`** | **`0543934da7b9f5e7e0dff8a172e201a5ffe8d779a41540b1b8ebbceda0a8830f`** | **`116,224 B`** | **`af0699e178b9b5d49197d7240f38eef68c7fa6c2e3e07f6d600f4a86440c5cc8`** | `2.360 ms` / `52.273 ms` | **`75 / 75` `allocates: null`** |
| **Stage 3** | `stage2` (self-hosted Kuda) | **`253,095 B`** | **`0543934da7b9f5e7e0dff8a172e201a5ffe8d779a41540b1b8ebbceda0a8830f`** | **`116,224 B`** | **`af0699e178b9b5d49197d7240f38eef68c7fa6c2e3e07f6d600f4a86440c5cc8`** | **`2.165 ms` / `68.605 ms`** | **`75 / 75` `allocates: null`** |

- **`FixedPointC = true`**: `sha256(stage2.c) == sha256(stage3.c)` (reproduced identically across non-race, `-race`, and `run_bootstrap.kd` runs).
- **`FixedPointBin = true`**: `sha256(stage2) == sha256(stage3)`.

---

## 3. Non-Quine Proof, Negative Diagnostics & C23 Batch Parser Parity

- **Novel External Program Compilation (`stage3`)**: Compiles an unseen multi-function `.kd` program (`@wire(size=8, align=4)` struct with default field, `enum OpKind : i32`, `match`, `fib_iter`, LIFO `defer`, lexical `arena` with folded `BASE_ARENA=64KiB*2`, physical unit literals, `@requires(n > 0)` + `@requires("d != 0")`, `println("{}")`, and 15 `assert`s) -> **`2,560 B` static ELF** -> executes cleanly with exact stdout `fib10=55 fib15=610 sum10=55 pkt=742 defer=93421 scale=50 arena=130976 dur=5250000000 tick=500100 money=1475 bytes=1049088` (exit `0`).
- **Live `@requires` Contract Trap (`ContractTrapOK=true`)**: Calling `positive_double(0)` exits non-zero with stderr `kuda-selfhost: contract @requires failed at line 3: n > 0`.
- **Negative Diagnostics (`3 / 3` PASS)**: Rejects `syntax`, `undefined_ident`, and `wire_size_mismatch` inputs with non-zero exit codes and line-numbered diagnostics on stderr.
- **Stage-2 Exported C23 Batch Parser Parity (`emit/c23parser`)**: `100 / 100` exact byte-for-byte S-expression parity against `gotreesitter` `internal/ccore` (`828,785 B` S-exprs, `121 / 121` named decl FieldMaps, SHA-256 `1c70a0acd36efc065c3fc0a9983f1a522416d8a6b883e969287ee30e9b2656c1`, `25.222 ms`, `0 / 16` engine allocs/syscalls).

---

## 4. Historical CLI & Go API (`bootstrap-go-archive`, `v0.15.1`)

The commands below apply to the retired Stage-0 Go binary archived at tag `bootstrap-go-archive` (`v0.15.1`), not the `v0.16.0+` pure-Kuda CLI:

```sh
# Run Stage 0 -> 1 -> 2 -> 3 cryptographic fixed-point verification + novel program + CST parity:
kuda bootstrap --json
kuda bootstrap --keep-dir /tmp/kuda-boot
kuda bootstrap --skip-parser-parity

# Export standalone zero-alloc C23 batch CST parser from grammar/kuda.bin:
kuda emit-c23-parser -o /tmp/kuda-c23parser
```

In the archived Go module, `github.com/odvcencio/kuda/selfhost` exposed `DefaultCompilerSource() []byte` and `RunBootstrap(ctx, BootstrapOptions) (*BootstrapReport, error)`.

See [`SPEC.md`](SPEC.md) and [`PACKAGES_AND_STDLIB.md`](PACKAGES_AND_STDLIB.md) for the surrounding toolchain.
