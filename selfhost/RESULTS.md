# Kuda Stage-1 → Stage-2 → Stage-3 Self-Hosting Fixed-Point Results

Self-hosted compiler source: [`selfhost/compiler.kd`](./compiler.kd) — a standalone single-file Kuda compiler written in Kuda (Lexer → Recursive-Descent AST Parser → Semantic Checker → Compile-Time Const Folder → Deterministic C23 Emitter), using static `.bss` arenas (zero heap allocations) and Plan 9 stdin/stdout filter I/O (`read`/`write` externs).

- **Source size**: `4,214` LOC (`139,253` bytes)
- **CST check (`grammar/kuda.bin` via `gotreesitter` / `taproot/walk`)**: `0` ERROR/MISSING nodes
- **C23 backend**: `ftlc 0.4.23 (x64-linux)` (discovered portably via `$FTLC` / `PATH` / `~/.local/bin/ftlc`) with `-std=gnu23 -O3 -Wall -Wextra -Werror --cache=off --facts=...`
- **All stages pass `-Wall -Wextra -Werror` with zero warnings and zero heap-allocating functions (`75/75` functions `allocates: null`)**

## Phase 7A Native Primitive Support in `compiler.kd`

- **`defer` statements**: LIFO unwinding on block exit (including nested `{ ... }` blocks and `arena` scopes), every `return` (preserving non-void return values via `_ret_<seq>` temporaries), and loop `break`/`continue` (zero runtime allocation).
- **`arena name(cap) { ... }` lexical bump-allocator blocks**: `_Alignas(16)` stack buffer with compile-time folded capacity expressions (e.g. `arena scratch(BASE_ARENA)` / `64KiB * 2`), `alloc`, `alloc_bytes`, `alloc_zeroed`, `remaining()`, `reset()`, and O(1) stack-frame release.
- **Physical unit literals & `const` expression folding**: duration (`ns`, `us`, `ms`, `s`, `m`, `h`), byte sizes (`B`, `KB`, `MB`, `GB`, `KiB`, `MiB`, `GiB`), and money (`$12.50`, `$7`, `$0.99` in integer cents), plus compile-time `const` folding (`+`, `-`, `*`, `/`, `%`, bitwise, shifts, comparisons, logical ops, unary `-`/`~`/`!`, `sizeof`, casts, and `const` references) and 64-bit inference for unsuffixed integer literals outside `int32` range.
- **`@requires(...)` runtime contract guards**: parses bare comparisons (`@requires(n > 0)`), bare identifiers/booleans, and quoted expressions (`@requires("d != 0")`), emitting entry guards that print `kuda-selfhost: contract @requires failed at line <line>: <expr>` to stderr and trap with exit code `2`.

## Cryptographic Fixed-Point Verification

Command:

```bash
bash ./selfhost/run_bootstrap.sh
```

| Stage | Input → Output | Emit Time (ms) | `ftlc` Compile Time (ms) | Emitted `.c` Size | Binary Size | Zero-Alloc Functions |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Stage 0 → 1 | Go `kuda` + `compiler.kd` → `stage1.c` → `stage1` | `24.645` | `69.449` | `485,766 B` | `118,208 B` | `75 / 75` |
| Stage 1 → 2 | `stage1 < compiler.kd` → `stage2.c` → `stage2` | `2.360` | `52.273` | `253,095 B` | `116,224 B` | `75 / 75` |
| Stage 2 → 3 | `stage2 < compiler.kd` → `stage3.c` → `stage3` | `2.165` | `68.605` | `253,095 B` | `116,224 B` | `75 / 75` |

### SHA-256 Digests

| Artifact | SHA-256 |
| --- | --- |
| `stage1.c` | `1ad62564f91544d731485cfd7b846ebfec3062c7ceae32167aa65b42d3294d13` |
| `stage2.c` | `0543934da7b9f5e7e0dff8a172e201a5ffe8d779a41540b1b8ebbceda0a8830f` |
| `stage3.c` | `0543934da7b9f5e7e0dff8a172e201a5ffe8d779a41540b1b8ebbceda0a8830f` |
| `stage1` ELF | `fb2111ada0461a7948a808dc67cf2a94780063366d3f642f6bc20876edc2ca11` |
| `stage2` ELF | `af0699e178b9b5d49197d7240f38eef68c7fa6c2e3e07f6d600f4a86440c5cc8` |
| `stage3` ELF | `af0699e178b9b5d49197d7240f38eef68c7fa6c2e3e07f6d600f4a86440c5cc8` |

- **`FixedPointC` (`sha256(stage2.c) == sha256(stage3.c)`)**: `true`
- **`FixedPointBin` (`sha256(stage2) == sha256(stage3)`)**: `true`
- Stage 1 emits `stage2.c` in `2.360 ms` (`10.4x` faster than Stage 0 Go frontend+emitter) and produces `47.9%` smaller C (`253,095 B` vs `485,766 B`).

## Non-Quine External Program & Contract Trap Proofs (`stage3`)

`stage3` compiles an unseen multi-function Kuda program exercising `@wire(size = 8, align = 4)` structs with field defaults, `enum OpKind : i32`, `match`, fixed arrays (`[4]i64`), iterative Fibonacci (`fib_iter`), `for` loops, LIFO `defer` across nested block exit and early `return`, `arena scratch(BASE_ARENA)` with `alloc_zeroed`/`alloc_bytes`/`remaining()`/`reset()`, folded physical unit `const`s (`64KiB * 2`, `5s + 250ms`, `500us + 100ns`, `$12.50 + $2.25`, `1MiB + 512B`), `@requires(n > 0)` + `@requires("d != 0")`, `println` with `{}` format interpolation, and `assert`:

- **Compiled binary (`novel`)**: `2,560 B` static ELF (`ftlc -std=gnu23 -O3 -Wall -Wextra -Werror`)
- **Stdout**: `fib10=55 fib15=610 sum10=55 pkt=742 defer=93421 scale=50 arena=130976 dur=5250000000 tick=500100 money=1475 bytes=1049088` (exit code `0`, all 15 assertions pass)
- **Live `@requires` contract trap**: `positive_double(0)` traps cleanly with non-zero exit and stderr `kuda-selfhost: contract @requires failed at line 3: n > 0`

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
- **Parity elapsed time**: `25.222 ms`

## Go API (`package selfhost`)

- `DefaultCompilerSource() []byte` — returns embedded `compiler.kd`
- `RunBootstrap(ctx context.Context, opts BootstrapOptions) (*BootstrapReport, error)` — runs Stage 0 → 1 → 2 → 3 in a temp directory (or `opts.WorkDir`), verifies C and binary fixed points, compiles and runs the unseen novel program and live `@requires` trap check with `stage3`, checks negative diagnostics, and optionally runs `emit/c23parser` 100/100 CST parity.

No compiled binaries or generated `stage*.c` files are stored in the repository.
