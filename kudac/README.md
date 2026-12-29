# `kudac/` — Pure-Kuda Compiler Architecture

`kudac/` holds the pure-Kuda compiler codebase (zero Go, zero C, zero heap allocation in the static compiler slabs). It is organized as **two cooperating layers**:

1. **`kudac/` (`pkg kudac`)** — The reusable frontend, semantic checker, formatter, linter, verifier, entity-CRDT merge engine, LSP/MCP servers, and multi-target IR/backends (`native`, `wasm32`, `gopkg`, `c23`).
2. **`kudac/standalone/` (`pkg main` + `runtime/` + `generator/`)** — The zero-dependency, self-hosting native package compiler and CLI that imports `pkg kudac` for checking, diagnostics, and tools while emitting `linux/amd64`, `linux/arm64`, and `darwin/arm64` binaries directly.

For standalone build flags, platform support, and package-size limits, see [`standalone/README.md`](standalone/README.md). For pure-Kuda coding conventions, see [`docs/IDIOMATIC_KUDA.md`](../docs/IDIOMATIC_KUDA.md).

## Layer 1: Compiler Library (`kudac/`)

Every module in `pkg kudac` operates over flat static `.bss` slabs with zero runtime heap allocation:

| File | Responsibility |
| --- | --- |
| `gtsv3.kd` | GTSV3 GLR=0 table-driven lexer and LR(1) CST parser with FNV-64a structural digests |
| `ast.kd` | Zero-copy CST-to-SoA declaration builder over `gtsv3.kd` slabs |
| `sema.kd` | Symbol table, Plan 9 capability propagation, `@wire`/`@fsm`, and type checking |
| `verify.kd` | Static verifier (`@constant_time` KD4401, proofs, contracts, layout invariants) |
| `lint.kd` | Watch-Out and quality linter (`KD7001`, `KD7003`, `KD7004`, `KD7010`, `KD7011`) |
| `fmt.kd` | Canonical idempotent source formatter over CST leaf spans (`fmt(fmt(src)) == fmt(src)`) |
| `doc.kd` | Exported API documentation extractor (`func`, `struct`, `enum`, `trait`, `@attrs`) |
| `entity.kd` | Declaration-level entity snapshot index and structural CRDT merge / diff |
| `pkg.kd` | `kuda.toml` manifest parser, dependency DAG cycle check, capability firewall, lock verifier |
| `test_runner.kd` | Test and `verify` block discovery and harness generator |
| `ir.kd`, `lower.kd` | Unit-level IR and AST-to-MIR lowering |
| `emit_abi.kd`, `emit_native.kd`, `native_image.kd`, `native_machine.kd`, `native_number.kd` | Direct native ABI, instruction writers (`amd64`/`arm64`), image layout, and numeric ops |
| `emit_wasm32.kd`, `emit_gopkg.kd`, `emit_c23.kd` | WebAssembly, Go package, and C23 backends |
| `lsp.kd`, `mcp.kd` | JSON-RPC Language Server Protocol and Model Context Protocol servers |
| `cli_main.kd` | Library command dispatcher invoked for single-file and checker-backed commands |

## Layer 2: Standalone Native Compiler (`kudac/standalone/`)

`kudac/standalone/` compiles full Kuda packages directly to native machine code without external assemblers or linkers, bundling `pkg kudac` and the pure-Kuda runtime (`native.libs`).

| Module(s) | Responsibility |
| --- | --- |
| `packages.kd`, `commands.kd`, `tools.kd` | CLI dispatch, command registry/help/flags, package loader, and Wave 5 CLI tools (`get`, `api`, `init`, `new`, `explain`, `explain-error`, `doctor`, `web-build`) |
| `scan.kd`, `literals.kd`, `decimal.kd`, `expand.kd` | Lexer, shared ASCII byte constants, string/multiline unescaping, decimal conversion, macro/inline expansion |
| `types.kd`, `constants.kd`, `enum.kd`, `traits.kd`, `infer.kd`, `access.kd`, `deprecated.kd` | Type table, const-generic parameters, enums, traits, inference, visibility/borrow checks, deprecations |
| `expression.kd`, `statement.kd`, `calls.kd`, `index.kd`, `errors.kd`, `bounds.kd`, `truth.kd` | Single-pass expression/statement compilation, calls, slicing/indexing, typed `Result`/`match` errors, bounds/proof elision, `bool` and number operands |
| `numeric.kd`, `operand.kd`, `registers.kd`, `stack.kd`, `convention.kd`, `sequence.kd`, `machine.kd` | x86-64 code generation, precedence/condition tables, register/stack layout, ABI, scheduling |
| `arm64.kd`, `arm64_operand.kd`, `arm64_image.kd`, `arm64_parallel.kd`, `arm64_vector.kd` | ARM64 instruction emitter, operands, string literals and check messages in the image, concurrency, and NEON vector lowering |
| `vector.kd`, `lanes.kd`, `parallel.kd`, `authority.kd`, `realtime.kd` | Auto-vectorization, SIMD lane ops, `par`/`chan`/`alt`, capability enforcement, `@budget`/realtime checks |
| `linux.kd`, `darwin.kd`, `darwin_parallel.kd`, `macho.kd`, `libsystem.kd`, `host.kd`, `output.kd`, `report.kd`, `check.kd`, `serve.kd` | ELF & Mach-O emitters, imports from libSystem and threads on macOS, host platform selection, atomic output staging, diagnostics, LSP/MCP bridging |
| `mir.kd`, `mir_ssa.kd`, `mir_build.kd`, `mir_expr.kd`, `mir_call.kd` | Intermediate form for `build --mir`: data model and driver, SSA construction, builder for statements, expressions and calls |
| `mir_opt.kd`, `mir_loops.kd`, `mir_verify.kd`, `mir_print.kd`, `mir_read.kd` | Passes, loop passes, verifier, printer and reader of the intermediate form |
| `mir_alloc.kd`, `mir_emit.kd`, `mir_amd64.kd`, `mir_arm64.kd` | Linear-scan register allocation, shared emitter, and the instructions of each processor |
| `mir_system.kd` | Forms of the builder that need the system library or one thread: `arena`, atomic operations, `min` and `max` |
| `mir_c.kd`, `c_program.kd`, `c_prelude.kd` | `build --target=c`: the C of each instruction and function, the file with its variables, literals and refusals, and the part that is the same in every file |
| `facts.kd`, `profile.kd`, `counts.kd`, `seal.kd`, `cell.kd`, `tape.kd`, `tape_arm64.kd`, `tapefile.kd`, `where.kd`, `testing.kd` | Function cost facts & `@assert_fact`, PGO counts, seccomp sealing, the sandbox of `kuda cell-run`, execution tape/replay/where, `kuda test` |
| `embed.kd` | `--embed name=path` opaque asset namespace and single-fd reader |
| `fetch.kd`, `fetch/main.kd` | Internal HTTPS helper program (hidden; [`kuda get`](standalone/README.md#fetch-a-module) uses the same client) |
| `get.kd`, `get/main.kd`, `runtime/get.kd` | `kuda get` without `git`: the program that downloads and unpacks a module, and its operations on files |
| `scheduler.kd` | Finds programs that use `net` only through a bundled library, so that they get the scheduler |
| `generator/` (`generate.kd`, `generate_lex.kd`, `generate_blob.kd`) | Pure-Kuda GTSV3 lexer/LR(1) parser table generator (`kuda grammar`) |
| `runtime/modules.kd`, `runtime/grammar.kd`, `runtime/serve.kd` | Embedded `pkg kudac` glue for module resolution, grammar table loading, and LSP/MCP serving |
| `runtime/math_str.kd` | Deterministic pure-Kuda math (`sin`/`cos`/`exp`/`log`/etc.), string, and cancellation helpers |
| `runtime/system.kd`, `runtime/darwin.kd`, `runtime/channel.kd`, `runtime/process.kd`, `runtime/output.kd`, `runtime/cell.kd` | OS syscall shims, channels, process execution, formatting output, namespaces and Landlock |
| `runtime/darwin_tasks.kd`, `runtime/darwin_net.kd` | The scheduler and the network on macOS, with `kqueue` |
| `runtime/tape.kd`, `runtime/tape_turns.kd`, `runtime/tape_where.kd`, `runtime/tape_system.kd` | Runtime execution recording, thread turns, replay `where` index, and the system calls of a tape build on Linux/arm64 and macOS |

## Self-Hosting Fixed Point

The standalone compiler bootstraps itself in clean stages using `scripts/selfhost_native.kd` (each stage compiles `kudac/standalone` with `--bundle kudac/standalone/native.libs` inside an isolated environment):

```text
seed (stage0/1) -> stage2 -> stage3 -> stage4
```

Reproducibility is verified cryptographically: **`sha256(stage2) == sha256(stage3) == sha256(stage4)`**.
(A 3-stage check verifies `sha256(stage2) == sha256(stage3)` from the pinned bootstrap seed.)

`scripts/bootstrap_stage0.kd` reaches the same bytes from C: it writes the compiler as `stage0.c`, compiles that with each C compiler that you name, and compares what those compilers build.

## Common Checks

Check both layers:

```sh
kuda check kudac
kuda check kudac/standalone
```

Run the standalone native verification suites against a built compiler binary `$S3`:

```sh
kuda run scripts/test_kudac_verdict.kd -- "$S3"
kuda run scripts/test_kudac_cli.kd -- "$S3"
kuda run scripts/test_kudac_tools.kd -- "$S3"
kuda run scripts/test_kudac_wave5_lang.kd -- "$S3"
kuda run scripts/test_kudac_facts.kd -- "$S3"
kuda run scripts/test_kudac_collections.kd -- "$S3"
kuda run scripts/test_kudac_vector.kd -- "$S3"
kuda run scripts/test_kudac_codegen.kd -- "$S3"
kuda run scripts/test_kudac_arm64.kd -- "$S3"
kuda run scripts/test_kudac_mir.kd -- "$S3"
kuda run scripts/test_kudac_c.kd -- "$S3"
kuda run scripts/test_kudac_darwin.kd -- "$S3"
kuda run scripts/test_kudac_darwin_tasks.kd -- "$S3"
kuda run scripts/test_kudac_fmt.kd -- "$S3"
kuda run scripts/test_kudac_seal.kd -- "$S3"
kuda run scripts/test_kudac_cell.kd -- "$S3"
kuda run scripts/test_kudac_tape.kd -- "$S3"
kuda run scripts/test_kudac_where.kd -- "$S3"
kuda run scripts/test_kudac_tape_cross.kd -- "$S3"
kuda run scripts/test_kudac_capacity.kd -- "$S3"
kuda run scripts/test_kudac_native_io.kd -- "$S3"
kuda run scripts/check_policy.kd
```
