# Kuda Stage-1 → Stage-2 → Stage-3 Self-Hosting Fixed-Point Results

Self-hosted compiler source: [`selfhost/compiler.kd`](./compiler.kd) — a standalone single-file Kuda compiler written in Kuda (Lexer → Recursive-Descent AST Parser → Semantic Checker → Deterministic C23 Emitter), using static `.bss` arenas (zero heap allocations) and Plan 9 stdin/stdout filter I/O (`read`/`write` externs).

- **Source size**: `3,640` LOC (`119,499` bytes)
- **CST check (`grammar/kuda.bin` via `gotreesitter` / `taproot/walk`)**: `0` ERROR/MISSING nodes
- **C23 backend**: `ftlc 0.4.23 (x64-linux)` with `-std=gnu23 -O3 -Wall -Wextra -Werror --cache=off --facts=...`
- **All stages pass `-Wall -Wextra -Werror` with zero warnings and zero heap-allocating functions (`65/65` functions `allocates: null`)**

## Cryptographic Fixed-Point Verification

Command:

```bash
KUDA_SELFHOST_VERIFY_PARITY=1 GOWORK=off go test -v -count=1 -timeout 180s ./selfhost
```

| Stage | Input → Output | Emit Time (ms) | `ftlc` Compile Time (ms) | Emitted `.c` Size | Binary Size | Zero-Alloc Functions |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Stage 0 → 1 | Go `kuda` + `compiler.kd` → `stage1.c` → `stage1` | `24.783` | `58.564` | `424,513 B` | `103,744 B` | `65 / 65` |
| Stage 1 → 2 | `stage1 < compiler.kd` → `stage2.c` → `stage2` | `2.447` | `68.296` | `218,201 B` | `101,312 B` | `65 / 65` |
| Stage 2 → 3 | `stage2 < compiler.kd` → `stage3.c` → `stage3` | `2.166` | `39.914` | `218,201 B` | `101,312 B` | `65 / 65` |

### SHA-256 Digests

| Artifact | SHA-256 |
| --- | --- |
| `stage1.c` | `aba7d652ebbb013c261ae917a963dbdbd6c36c1e57dff6b381ae685aa91d9917` |
| `stage2.c` | `4d831b23eb5c922b2e413a183421cec5b952204c47ed15ce48feb6c1f85477ef` |
| `stage3.c` | `4d831b23eb5c922b2e413a183421cec5b952204c47ed15ce48feb6c1f85477ef` |
| `stage1` ELF | `326fe58b31bdfc812acfb5bed28f70937f85a74b1557948c5a337b35abac27d2` |
| `stage2` ELF | `06540c271260de0041b214b6d20160b479fbde244cd10042311468e3c5ddff78` |
| `stage3` ELF | `06540c271260de0041b214b6d20160b479fbde244cd10042311468e3c5ddff78` |

- **`FixedPointC` (`sha256(stage2.c) == sha256(stage3.c)`)**: `true`
- **`FixedPointBin` (`sha256(stage2) == sha256(stage3)`)**: `true`
- Stage 1 emits `stage2.c` in `2.447 ms` (`10.1x` faster than Stage 0 Go frontend+emitter) and produces `48.6%` smaller C (`218,201 B` vs `424,513 B`).

## Non-Quine External Program Proof (`stage3`)

`stage3` compiles an unseen multi-function Kuda program exercising `@wire(size = 8, align = 4)` structs with field defaults, `enum OpKind : i32`, `match`, fixed arrays (`[4]i64`), iterative Fibonacci (`fib_iter`), `for` loops, `println` with `{}` format interpolation, and `assert`:

- **Compiled binary (`novel`)**: `1,408 B` static ELF (`ftlc -std=gnu23 -O3 -Wall -Wextra -Werror`)
- **Stdout**: `fib10=55 fib15=610 sum10=55 pkt=742` (exit code `0`, all 4 assertions pass)

## Negative Diagnostic Checks (`stage3`)

| Case | Result |
| --- | --- |
| Syntax error (`pub fn broken( -> i32 { return 1; }`) | Non-zero exit; `kuda-selfhost: line 1: expected param name '->'` (plus follow-on diagnostics) |
| Undefined identifier (`return missing_var;`) | Non-zero exit; `kuda-selfhost: line 1: undefined identifier 'missing_var'` |
| `@wire` size mismatch (`@wire(size = 4, align = 4)` on 8-byte struct `Bad`) | Non-zero exit; `kuda-selfhost: line 2: @wire size mismatch for struct 'Bad'` |

## C23 Batch Parser CST Parity Receipt (`emit/c23parser`)

- **Matched files**: `100 / 100`
- **Total S-expression bytes**: `828,785 B`
- **FieldMap named declarations**: `121 / 121` (`taproot` == `c23`)
- **Go S-expr SHA-256**: `1c70a0acd36efc065c3fc0a9983f1a522416d8a6b883e969287ee30e9b2656c1`
- **C23 S-expr SHA-256**: `1c70a0acd36efc065c3fc0a9983f1a522416d8a6b883e969287ee30e9b2656c1`
- **Parity elapsed time**: `23.741 ms`

## Go API (`package selfhost`)

- `DefaultCompilerSource() []byte` — returns embedded `compiler.kd`
- `RunBootstrap(ctx context.Context, opts BootstrapOptions) (*BootstrapReport, error)` — runs Stage 0 → 1 → 2 → 3 in a temp directory (or `opts.WorkDir`), verifies C and binary fixed points, compiles and runs the unseen novel program with `stage3`, checks negative diagnostics, and optionally runs `emit/c23parser` 100/100 CST parity.

No compiled binaries or generated `stage*.c` files are stored in the repository.
