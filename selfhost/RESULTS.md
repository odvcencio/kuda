# Kuda Stage-1 → Stage-2 → Stage-3 Self-Hosting Fixed-Point Results

Self-hosted compiler source: [`selfhost/compiler.kd`](./compiler.kd) — a standalone single-file Kuda compiler written in Kuda (Lexer → Recursive-Descent AST Parser → Semantic Checker → Compile-Time Const Folder → Deterministic C23 Emitter), using pure static `.bss` in-memory arenas (zero heap allocations, zero `memfs` inside compiler passes) and Plan 9 stdin/stdout filter I/O (`read`/`write` externs).

- **Source size**: `4,974` LOC (`170,650` bytes)
- **CST check (`grammar/kuda.bin` via `gotreesitter` / `taproot/walk`)**: `0` ERROR/MISSING nodes
- **C23 backend**: `ftlc 0.4.23 (x64-linux)` (discovered portably via `$FTLC` / `PATH` / `~/.local/bin/ftlc`) with `-std=gnu23 -O3 -Wall -Wextra -Werror --cache=off --facts=...`
- **All stages pass `-Wall -Wextra -Werror` with zero warnings and zero heap-allocating functions (`82/82` functions `allocates: null`)**

## Phase 14A Native Primitive Support in `compiler.kd`

- **`@fsm(initial = ..., terminal = ..., allow_self = ...)` + `@transition("From -> To1 | To2", ...)` enums**: parses and validates state-machine graphs on `enum` declarations and synthesizes all 5 zero-alloc typed helpers (`<E>_initial()`, `<E>_state_count()`, `<E>_is_terminal(s)`, `<E>_can_transition(from, to)`, and `<E>_transition(from, to) -> !<E>`), plus `!T` result types, postfix `?` early-error propagation, `.err`/`.val`, `.is_ok()`, `.is_err()`, and `.unwrap_or(default)`.
- **Opt-in Zero-Alloc OS/FS/String CLI Primitives** (emitted strictly when used so compiler stages stay lean `int main(void)`):
  - `os::argc()`, `os::argv(i)` (captures `argc`/`argv` when `need_os_io == 1`)
  - `fs::exists(path)`, `fs::read_file(arena, path) -> ![]u8`, `fs::write_file(path, data) -> !usize` (raw Linux x86-64 `faccessat`/`openat`/`lseek`/`read`/`write`/`close` syscalls, zero libc heap allocs)
  - `str::from_bytes`, `str::as_bytes`, `str::split_line`, `str::slice`, `str::contains`, `str::eq`, `str::starts_with`, and multi-arg `{}` `println`/`eprintln`
- **Previously added Phase 7A primitives (preserved)**: LIFO `defer` (block exit, `arena` exit, every `return`, loop `break`/`continue`), `arena name(cap) { ... }` with const-folded caps (`alloc`, `alloc_bytes`, `alloc_zeroed`, `remaining()`, `reset()`), physical unit literals (`ns`/`us`/`ms`/`s`/`m`/`h`, `B`/`KB`/`MB`/`GB`/`KiB`/`MiB`/`GiB`, `$`/cents) + `const` folding + `i64` inference outside `int32` range, and `@requires(...)` runtime contract guards.

## Cryptographic Fixed-Point Verification

Command:

```bash
kuda run selfhost/run_bootstrap.kd
```

| Stage | Input → Output | Emit Time (ms) | `ftlc` Compile Time (ms) | Emitted `.c` Size | Binary Size | Zero-Alloc Functions |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Stage 0 → 1 | Go `kuda` + `compiler.kd` → `stage1.c` → `stage1` | `32.765` | `98.193` | `617,518 B` | `141,824 B` | `82 / 82` |
| Stage 1 → 2 | `stage1 < compiler.kd` → `stage2.c` → `stage2` | `3.338` | `95.489` | `308,458 B` | `140,096 B` | `82 / 82` |
| Stage 2 → 3 | `stage2 < compiler.kd` → `stage3.c` → `stage3` | `4.018` | `85.822` | `308,458 B` | `140,096 B` | `82 / 82` |

### SHA-256 Digests

| Artifact | SHA-256 |
| --- | --- |
| `stage1.c` | `d8e631244c11c699b53cabefa2b3e27136aa7580932b453ce94f3cf792746d56` |
| `stage2.c` | `336bebffbfa6656333b3f717df5c5daee2bae2c8b494b206860dc96743f2931b` |
| `stage3.c` | `336bebffbfa6656333b3f717df5c5daee2bae2c8b494b206860dc96743f2931b` |
| `stage1` ELF | `f1e4849d47f73d96f6f2387ec136d7dffc0e837657ef29d7586a96cd8cbaea34` |
| `stage2` ELF | `2175751d4024c0f468313d864557d5f8c4000256a44b5f0dfb60e720b6069cad` |
| `stage3` ELF | `2175751d4024c0f468313d864557d5f8c4000256a44b5f0dfb60e720b6069cad` |

- **`FixedPointC` (`sha256(stage2.c) == sha256(stage3.c)`)**: `true`
- **`FixedPointBin` (`sha256(stage2) == sha256(stage3)`)**: `true`
- Stage 1 emits `stage2.c` in `3.338 ms` (`9.8x` faster than Stage 0 Go frontend+emitter) and produces `50.0%` smaller C (`308,458 B` vs `617,518 B`).

## Real Dogfood Proof: `@fsm` + `kdgrep`-Style OS/FS CLI (`stage3`)

`stage3` compiles a real `@fsm` + `kdgrep`-style file-searching CLI exercising `@fsm(initial = Idle, terminal = "Done | Failed")`, `@transition(...)`, `ScanState_initial`, `ScanState_state_count`, `ScanState_is_terminal`, `ScanState_can_transition`, `ScanState_transition` (legal `?` chaining and illegal `.is_err()` rejection), `os::argc`/`os::argv`, `fs::exists`, `fs::read_file` into lexical `arena scratch(64KiB)`, `str::from_bytes`/`str::split_line`/`str::contains`/`str::slice`/`str::as_bytes`, `fs::write_file`, and multi-arg `{}` `println`:

- **`stage3` emit time**: `0.418 ms`
- **`ftlc -std=gnu23 -O3 -Wall -Wextra -Werror` compile time**: `8.438 ms`
- **Compiled binary (`kdgrep_dogfood`)**: `5,952 B` static ELF, **`10 / 10` functions zero-alloc (`allocates: null`)**
- **Live stdout** (against mixed `\r\n`/`\n` temp file with CLI args `KUDA_OK <in> <out>`):
  ```text
  MATCH 1: alpha: KUDA_OK first hit
  MATCH 3: gamma: KUDA_OK second hit
  SUMMARY lines=4 matches=2 states=5 terminal=true
  ```
- **Written output file (`fs::write_file` + `fs::exists`)**: `alpha`

## Non-Quine External Program & Contract Trap Proofs (`stage3`)

- **Novel program** (`@wire(size = 8, align = 4)` defaults, `enum`/`match`, `[4]i64`, `fib_iter`, `for`, LIFO `defer`, `arena scratch(BASE_ARENA)` w/ `64KiB * 2`, folded units `5s + 250ms` / `500us + 100ns` / `$12.50 + $2.25` / `1MiB + 512B`, `@requires(n > 0)` + `@requires("d != 0")`, `println("{}")`, 15 `assert`s): `2,560 B` static ELF, stdout `fib10=55 fib15=610 sum10=55 pkt=742 defer=93421 scale=50 arena=130976 dur=5250000000 tick=500100 money=1475 bytes=1049088` (exit `0`).
- **Live `@requires` contract trap**: `positive_double(0)` traps cleanly with non-zero exit and stderr `kuda-selfhost: contract @requires failed at line 3: n > 0`.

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
- **Parity elapsed time**: `27.293 ms`

## Go API (`package selfhost`)

- `DefaultCompilerSource() []byte` — returns embedded `compiler.kd`
- `RunBootstrap(ctx context.Context, opts BootstrapOptions) (*BootstrapReport, error)` — runs Stage 0 → 1 → 2 → 3 in a temp directory (or `opts.WorkDir`), verifies C and binary fixed points, compiles and runs the unseen novel program, live `@requires` trap check, and `@fsm` + `kdgrep`-style OS/FS CLI dogfood binary with `stage3`, checks negative diagnostics, and optionally runs `emit/c23parser` 100/100 CST parity.

No compiled binaries or generated `stage*.c` files are stored in the repository.
