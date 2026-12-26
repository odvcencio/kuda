# Self-Hosting & Cryptographic Fixed Point (`selfhost/`)

Kuda (`δ&`) ships a real, non-trivial **self-hosted Kuda compiler written in Kuda** (`selfhost/compiler.kd`: **`3,640` LOC**, `119,499 B`, `0` CST errors under `grammar/kuda.bin`) that compiles itself through **Stage 0 -> Stage 1 -> Stage 2 -> Stage 3** to a **bit-for-bit cryptographic fixed point** across both generated C23 source and static x86-64 ELF binaries.

---

## 1. Compiler Architecture (`selfhost/compiler.kd`)

`compiler.kd` is a genuine Plan 9-style stdin/stdout filter (`read`/`write` externs, static `.bss` arenas, zero `malloc`) implementing the full four-phase pipeline over the self-hosting subset of Kuda (`pkg`, `const`, `struct`, `@wire`, `enum`, `match`, `fn`, `uses`, `let`/`var`, `if`/`else`, `while`/`for`, `return`, `break`/`continue`, arrays/slices/pointers, calls, structs/fields, arithmetic/bitwise/comparison/logical ops, string/char/int literals, `extern`, `println("{}")`, and `assert`):

1. **Lexer** — Tokenizes arbitrary `.kd` source from stdin into a static token arena with line/column spans.
2. **Recursive-Descent Parser** — Builds an indexed AST arena (`Idx`-style integer indices, zero pointers/GC).
3. **Semantic Checker** — Validates types, locals, functions, structs (including `@wire(size=N, align=A)` exact sizes and field defaults), `uses` rows, and reports line-numbered errors on stderr.
4. **Deterministic C23 Emitter** — Emits clean GNU23/C23 (`-std=gnu23 -O3 -Wall -Wextra -Werror`) with zero timestamps, zero pointer-hash iteration order, and dead-field-clean telemetry headers.

---

## 2. Verified Stage 0 -> Stage 3 Fixed-Point Receipts (`ftlc 0.4.23`)

Measured via `selfhost.RunBootstrap` / `bash ./selfhost/run_bootstrap.sh` (`0.348 s` total 3-stage bootstrap, `ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --cache=off --facts=...`, **0 warnings**):

| Stage | Driver | Emitted C23 Bytes | C23 Source SHA-256 | Static ELF Bytes | ELF Binary SHA-256 | Emit / Compile Time | `ftlc --facts` Zero-Alloc |
|---|---|---:|---|---:|---|---|---|
| **Stage 1** | Stage 0 (Go `frontend` + `emit/c23`) | `424,513 B` | `aba7d652ebbb013c261ae917a963dbdbd6c36c1e57dff6b381ae685aa91d9917` | `103,744 B` | `326fe58b31bdfc812acfb5bed28f70937f85a74b1557948c5a337b35abac27d2` | `24.783 ms` / `58.564 ms` | **`65 / 65` `allocates: null`** |
| **Stage 2** | `stage1` (self-hosted Kuda) | **`218,201 B`** | **`4d831b23eb5c922b2e413a183421cec5b952204c47ed15ce48feb6c1f85477ef`** | **`101,312 B`** | **`06540c271260de0041b214b6d20160b479fbde244cd10042311468e3c5ddff78`** | `2.447 ms` / `68.296 ms` | **`65 / 65` `allocates: null`** |
| **Stage 3** | `stage2` (self-hosted Kuda) | **`218,201 B`** | **`4d831b23eb5c922b2e413a183421cec5b952204c47ed15ce48feb6c1f85477ef`** | **`101,312 B`** | **`06540c271260de0041b214b6d20160b479fbde244cd10042311468e3c5ddff78`** | **`2.166 ms` / `39.914 ms`** | **`65 / 65` `allocates: null`** |

- **`FixedPointC = true`**: `sha256(stage2.c) == sha256(stage3.c)` (reproduced identically across non-race, `-race`, and `run_bootstrap.sh` runs).
- **`FixedPointBin = true`**: `sha256(stage2) == sha256(stage3)`.

---

## 3. Non-Quine Proof, Negative Diagnostics & C23 Batch Parser Parity

- **Novel External Program Compilation (`stage3`)**: Compiles an unseen multi-function `.kd` program (`@wire(size=8, align=4)` struct with default field, `enum OpKind : i32`, `match`, `[4]i64`, `fib_iter`, `for`, `println("{}")`, `assert`) -> **`1,408 B` static ELF** -> executes cleanly with exact stdout `fib10=55 fib15=610 sum10=55 pkt=742` (exit `0`).
- **Negative Diagnostics (`3 / 3` PASS)**: Rejects `syntax`, `undefined_ident`, and `wire_size_mismatch` inputs with non-zero exit codes and line-numbered diagnostics on stderr.
- **Stage-2 Exported C23 Batch Parser Parity (`emit/c23parser`)**: `100 / 100` exact byte-for-byte S-expression parity against `gotreesitter` `internal/ccore` (`828,785 B` S-exprs, `121 / 121` named decl FieldMaps, SHA-256 `1c70a0acd36efc065c3fc0a9983f1a522416d8a6b883e969287ee30e9b2656c1`, `23.351 ms`, `0 / 16` engine allocs/syscalls).

---

## 4. CLI & Go API

```sh
# Run Stage 0 -> 1 -> 2 -> 3 cryptographic fixed-point verification + novel program + CST parity:
kuda bootstrap --json
kuda bootstrap --keep-dir /tmp/kuda-boot
kuda bootstrap --skip-parser-parity

# Export standalone zero-alloc C23 batch CST parser from grammar/kuda.bin:
kuda emit-c23-parser -o /tmp/kuda-c23parser
```

In Go, `github.com/odvcencio/kuda/selfhost` exposes `DefaultCompilerSource() []byte` and `RunBootstrap(ctx, BootstrapOptions) (*BootstrapReport, error)`.

See [`SPEC.md`](SPEC.md) and [`PACKAGES_AND_STDLIB.md`](PACKAGES_AND_STDLIB.md) for the surrounding toolchain.
