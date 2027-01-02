# Kuda Style Guide

**Make the package the unit of development, testing, and verification. Make the manifest the boundary for dependencies and capabilities. Make the executable the boundary for application policy.**

This guide is the companion to [`IDIOMATIC_KUDA.md`](IDIOMATIC_KUDA.md). That guide covers line-level idioms (constants, guards, errors, literals, formatting). This guide answers project-level questions: where code belongs, who owns its resources, how to test and verify it, and what evidence to gather before shipping.

Read it offline with `kuda style` or `kuda style <section>` (for example `kuda style testing` or `kuda style capabilities`).

> [!NOTE]
> Sections reflect **`v0.26.0` behavior** with the pure-Kuda native compiler: full non-`main` `uses` enforcement (`#715`), `kuda verify --strict` and MCP `contracts` (`#712`), transitive `KD4202`, `std.cell` + `std.window` + `/window:{rw,ctl}` + Linux `--wayland-display` (`#722`) + pinned desktop cells, ML-DSA-65 signed `--seal` receipts + `--facts`/`--require-facts` + `--proof`/`--require-proof` 4-file staging, `C2SP/wycheproof` + OpenSSL 3.0.13 differential crypto suites (`#723`), lazy on-demand bundled stdlib checking (`#719`), 4-target bit-exact `KDFN1`/`.kfc` cache + `--jobs` parallel MIR (`#669`, `#675`, `#718`, `#726`), warm CoW `kuda daemon` (`#720`, `#725`), portable `@kernel` (`ptx|wgsl|metal|spirv`), MIR `@grad` (`KD2602`), recursive `kuda test --cell`/`--embed`/`--changed`, `kuda fix` `KD7015`/`KD7019` auto-remediation, and explicit `Vec<f32, 4>`/`Vec<f64, 2>`/`Vec<i32, 4>`/`Vec<u32, 4>` on `wasm32` `simd128` (`#631`) + zero-import `std.sci` with certified transcendentals (`#713`). Planned roadmap extensions are explicitly labeled.

## 1. Start with a package

Put a package in one directory. Give it one purpose and one package name. Put its tests in the same directory. Start with one file and split it when the names of the parts become clear.

```text
counter/
    kuda.toml
    counter.kd
    counter_test.kd
```

`counter.kd`:

```kuda
pkg counter

func Next(n: u32) -> u32 {
    return n + 1
}
```

`counter_test.kd`:

```kuda no_check
pkg counter

test "Next advances the counter by one" {
    assert(Next(41) == 42)
}
```

Run the three complementary checks:

```sh
kuda check .
kuda test .
kuda verify .
```

Each command produces different evidence:

- `kuda check` checks types, borrows, capabilities, and compiler invariants.
- `kuda test` compiles and runs each `test` block in a fresh process.
- `kuda verify` checks the supported subset of `verify` blocks, contracts, and protocol models statically; unsupported forms stay `UNPROVEN` (see [`VERIFICATION.md`](VERIFICATION.md)).

See [`VERIFICATION.md`](VERIFICATION.md) for the exact scope of each check.

## 2. Lay out a library

Keep the common public API at the module root. Add a subpackage only when it has an independent purpose, dependency set, or public API.

```text
codec/
    kuda.toml
    kuda.lock
    README.md
    codec.kd
    codec_test.kd
    decoder.kd
    decoder_test.kd
    encoder.kd
    encoder_test.kd
    testdata/
        empty.bin
        truncated.bin
    internal/
        tables/
            tables.kd
            tables_test.kd
    examples/
        decode/
            kuda.toml
            main.kd
```

Rules:

- Keep the common API at the module root so callers import one obvious package.
- Put implementation-only packages under `internal/` so external consumers do not import them.
- Keep test fixtures in `testdata/`. Fixtures contain data, including source text when testing a compiler or parser.
- Give runnable examples their own `kuda.toml` when they need capabilities (such as `/fs:ro` or `/io/stdout:wo`) that the library itself does not need.
- Keep libraries free of command-line parsing, `os.exit`, and application configuration.

## 3. Lay out an application

Keep `main.kd` thin: read configuration, acquire resources, call application packages, and translate results into an exit status.

```text
ledger/
    kuda.toml
    kuda.lock
    README.md
    ledger.kd
    ledger_test.kd
    storage/
        wal.kd
        wal_test.kd
        recovery.kd
        recovery_test.kd
    wire/
        frame.kd
        frame_test.kd
    cmd/
        ledgerd/
            kuda.toml
            kuda.lock
            main.kd
            config.kd
            config_test.kd
        ledgerctl/
            kuda.toml
            kuda.lock
            main.kd
    scripts/
        ci.kd
        release.kd
```

Rules:

- Keep application logic callable without constructing a command line or spawning a subprocess.
- A small single-binary application can start with `main.kd` at the root. Move entry points into `cmd/<name>/` once the repository gains a reusable library, a second executable, or a distinct capability profile.
- Write automation scripts in Kuda (`scripts/*.kd`) and run them with `kuda run`. Avoid Makefiles and shell scripts.

## 4. Organize a workspace

Use `[workspace].members` in the root `kuda.toml` to list independently managed projects. Give each member its own dependencies and capability ceiling.

```text
platform/
    kuda.toml
    README.md
    codec/
        kuda.toml
        codec.kd
        codec_test.kd
    engine/
        kuda.toml
        engine.kd
        engine_test.kd
    cmd/
        server/
            kuda.toml
            main.kd
        inspect/
            kuda.toml
            main.kd
    web/
        dashboard/
            kuda.toml
            main.kd
    scripts/
        ci.kd
```

**Create a manifest when the boundary earns one.** An ordinary implementation directory does not need a `kuda.toml`. A separately shipped executable, an independently consumed library, or a component with a different permission ceiling does.

In `v0.26.0+`, recursive `kuda test ./...` respects nested `kuda.toml` files as module boundaries: it does not silently cross into unrelated sub-modules, reports skipped boundaries explicitly as `SKIP`, and includes root `[workspace].members` once (deduplicated).

## 5. Name files, packages, and public APIs

| Purpose | Convention |
| --- | --- |
| Package | `storage`, `search`, `wire` |
| Implementation | `checkpoint.kd` |
| Colocated tests | `checkpoint_test.kd` |
| Shared test helpers | `helpers_test.kd` |
| Platform implementation | `socket.windows.kd`, `socket.linux.kd`, `socket.darwin.kd`, `socket.ios.kd` |
| Platform tests | `socket.windows_test.kd` |
| Standalone formal model | `checkpoint_verify.kd` |
| Protocol model | `checkpoint.protocol` |
| Shader | `lighting.sel` |
| Executable entry point | `cmd/<name>/main.kd` |

Rules:

- Use lowercase descriptive filenames.
- Keep one `pkg` declaration across all `.kd` files in a directory, including its `*_test.kd` files.
- Use exported names for the API consumers need.
- Let the package name carry context: prefer `search.Open` over `search.SearchOpen` for new APIs.
- Avoid catch-all packages named `util`, `common`, or `misc`.
- Name files after responsibilities, and split a large file when a responsibility becomes independently understandable.
- Use a dot before platform suffixes (`render.linux.kd`, not `render_linux.kd`). Names without a dot stay common to all targets.

Do not rename large existing public APIs just to adopt the naming guide. Apply it to new APIs and planned compatibility changes.

## 6. Keep dependencies and capabilities local

Give each executable its own manifest so library consumers do not see CLI or server permissions in the library's policy.

A pure library manifest:

```toml
[package]
name = "codec"
version = "0.1.0"
edition = "2026"

[capabilities]
allow = []
```

The CLI command manifest in `cmd/codec/kuda.toml`:

```toml
[package]
name = "codec_cli"
version = "0.1.0"
edition = "2026"

[dependencies]
codec = { path = "../.." }

[capabilities]
allow = ["/fs:ro", "/io/stdout:wo", "/io/stderr:wo"]
```

### Zero-dependency first: concrete layer bar

Kuda ships 62 embedded `std.*` modules (59 named `std.*` entries in `native.libs` plus compiler-linked `std.text`, `std.crypto`, and `std.sort`, alongside 7 `--browser=` modules in `v0.26.0`; `std.gpu.pprof` is added on `main` post-`v0.26.0` in `#733`) covering networking, TLS 1.3/mTLS, post-quantum cryptography, parsers, scientific math/AD, shaders, rendering, typography, windows, and sandboxes. Hold external dependencies to a high bar:

- **Stay on `std.*` alone** for CLIs, APIs, parsers, crypto, protocols, scientific kernels, desktop tools, and all 3D rendering (`std.selena`, `std.render`, `std.mtlx`, `std.usda`, `std.camera`, `std.scene`, `std.scene3d`, `std.stage`, `std.studio`, `std.keyframes`, `std.color`, `std.gpu`, `std.window`, and `stdlib/browser/*`).
- **Add [Shimu](https://github.com/odvcencio/shimu)** only when you need its web framework utilities layered on top of `std.http` and `std.web` (file-based routing, zero-alloc chunked SSR, CSRF/OAuth/session actions, single-file reactive `.kdm` / `shimu split`, KDB v1 binary patches + `optimistic.js`, reactive DAG + DeltaDB CMS/PGWire group-commit, HTTP/2 + ALPN + PQ mesh hub, `shimu verify --app`/`plan`/`release`/`replay`, and web utilities such as SEO/feeds, assetpipe/imagepipe, content, rate limiting, traps, syntax highlighting, API reference, telemetry, WebMCP, and UI components).
- **Add [DeltaDB](https://github.com/odvcencio/deltadb)** only when embedded files and caller-owned in-memory slices are not enough and you need a multimodel persistent or distributed database (SQL transactions, KV/RESP3, vector search, full-text, PGWire v3, Raft).

### What isolation means in `v0.26.0+`

The compiler enforces three distinct boundaries:

1. Every non-hidden function (exported or private) and callback must declare minimal `uses` rows covering its direct and transitive capability requirements (`KD4201`, `#715`), while `@audited_unsafe` encapsulates `/unsafe/*` rights. Native builds collect capabilities transitively from the sources actually loaded through the import graph and enforce the root `[capabilities].allow` ceiling (`KD4202`), including `/window:{rw,ctl}` and `/gpu:{rw,ctl}`.
2. Manifest inspection (`kuda check kuda.toml`, `kuda audit`) and lock generation walk the module source tree, enforce transitive `KD4202`, and stop at nested `kuda.toml` files.
3. The root project's `allow` limits the build. A dependency's own `allow` does not impose its ceiling on its consumers.

Because of (1), importing a pure subpackage does not automatically inherit every capability listed in a repository's root manifest. Sub-manifests still give you clean isolation for command builds, dependency declarations, audits, and lock ownership.

Rules:

- Declare `allow` explicitly. An omitted ceiling is unrestricted; `allow = []` permits no recognized capabilities.
- Give each executable the smallest ceiling its imported code requires (for example `/fs:ro`, `/window:rw`, `/gpu:rw`).
- Separate privileged adapters (filesystem, network, process, window, GPU) from pure computation.
- Use dependency `caps` or `pure` constraints where the contract warrants them.
- Keep test-only permissions out of production policy.
- Inspect declarations with `kuda explain --caps` and project policy with `kuda audit`.
- Use `--seal=strict --facts --proof=<verdict.json> --sign-key=<key>` with `kuda verify-receipt --require-signed --pubkey "$TRUSTED_PUBKEY" --require-facts --require-proof`, Linux `kuda cell-run`, or desktop `std.cell.SpawnPinned` when OS-enforced runtime confinement and signed proof-carrying provenance are required; manifest checks alone do not confine an unsealed process.

Planned roadmap item: `[test].allow` for declaring test-only capability ceilings separate from production `[capabilities].allow`.

## 7. Build for native, browser, WebAssembly, and Selena

Organize code by execution environment and responsibility:

```text
studio/
    kuda.toml
    scene/
        model.kd
        model_test.kd
    cmd/
        studio/
            kuda.toml
            main.kd
    web/
        editor/
            kuda.toml
            main.kd
    wasm/
        geometry/
            kuda.toml
            geometry.kd
            geometry_test.kd
    shaders/
        lighting.sel
        composite.sel
        scene.sel
    scripts/
        build.kd
```

| Environment | Owns | Keep outside |
| --- | --- | --- |
| Native | Files, sockets, processes, devices, application lifecycle | Browser object access |
| Browser | DOM, browser events, worklets, JS integration | Native filesystem and process calls |
| Wasm32 | Numeric kernels, `simd128` `[M]f32` loops, zero-import `std.sci`, explicit buffers | Host-dependent operations |
| Selena | GPU computation, shading, bindings, pass graphs | Application orchestration |

`v0.26.0+` build commands:

```sh
kuda build -o studio ./cmd/studio
kuda build --jobs=4 -o studio ./cmd/studio
kuda daemon start && kuda build --daemon -o studio ./cmd/studio
kuda build --direct-display -o viewer ./cmd/viewer
kuda build --wayland-display -o viewer ./cmd/viewer
kuda build --target=ptx -o kernel.ptx ./kernels/op.kd
kuda build --target=browser -o editor.mjs web/editor/main.kd
kuda build --target=wasm32 -o geometry.wasm ./wasm/geometry
kuda selena --check shaders/scene.sel
```

Rules:

- Share pure algorithms where all intended targets support them (including `std.sci` on native and zero-import `wasm32`).
- Keep `x.browser` confined to browser entry points and adapters; browser builds can link local packages, embed binary assets, and import `std.scene`, `std.water`, `std.camera`, `std.render`, and `std.scene3d`.
- Give Wasm modules a small, documented export surface with explicit buffer sizes, offsets, numeric widths, and ownership.
- Do not assume `usize` has the same width on native (64-bit) and Wasm32 (32-bit).
- Check Selena bindings and pass graphs together. Batch GPU work and preserve coarse `/gpu` and `/dom` boundaries.
- Build generated assets reproducibly. Keep generated `.js`, `.wasm`, and shader binaries out of source trees unless they are explicitly distributed artifacts.

Known `v0.26.0+` limits:

- `[targets].enabled` currently records intent without enforcing builds.
- Direct Vulkan display (`--direct-display`) and pure-GPU Wayland Vulkan WSI (`--wayland-display`) target Linux/amd64 window programs only.
- Cross-vendor GPU silicon dispatch parity for portable `@kernel` backends (`ptx|wgsl|metal|spirv`) remains unverified.

## 8. Put tests beside the code (testing)

A reader who finds `wav.kd` should find `wav_test.kd` beside it. A reader who edits the package should be able to run `kuda test .`.

```text
audio/wav/
    wav.kd
    wav_test.kd
    reader.kd
    reader_test.kd
    testdata/
        truncated.wav
```

Example:

```kuda no_check
pkg audio.wav

test "Header writes the PCM16 data length" {
    var data: [48]u8

    assert(Header(data[..], 2, 44100))
    assert(data[34] == 16)
    assert(data[40] == 4)
}

test "Header rejects an incomplete stereo frame" {
    var data: [47]u8

    assert(!Header(data[..], 2, 44100))
}
```

Rules:

- Use `test "behavior" { ... }` (canonical spelling; `unit` remains accepted for compatibility).
- Use the production `pkg` name and call package functions directly.
- Give each independent behavior its own named test.
- Keep shared test helpers in `*_test.kd` (for example `helpers_test.kd`).
- Use table-driven loops for related inputs sharing one contract.
- Include observed values and inputs in failure messages (`assert(got == want, "got {got}, want {want}")`).
- Test boundaries, empty inputs, malformed inputs, capacity limits, and error paths.
- Use fresh storage and deterministic seeds; never depend on execution order.
- Never write an assertion dispatcher in `func main()` inside `*_test.kd` (`KD7020` in `kuda lint --strict`).
- Never place `verify` blocks inside `*_test.kd` (`KD7021` in `kuda lint --strict`; directory `kuda verify` skips `*_test.kd`).
- Never create a separate `tests/main.kd` package just to test a library.

The native runner executes each test in a fresh process, isolating package globals. It does **not** automatically isolate external files, ports, databases, or subprocesses.

`v0.26.0+` test commands:

```sh
kuda test .
kuda test ./storage
kuda test ./storage/wal_test.kd
kuda test ./...
kuda test ./storage/...
kuda test ./storage ./wire
kuda test --list ./...
kuda test --json ./...
kuda test --fn Append ./storage
kuda test --changed ./storage
kuda test --cell ./storage
kuda test --embed name=path ./storage
kuda test --require-tests ./...
```

Exit codes: `0` when all selected tests pass, `1` when any test fails, `2` on invalid arguments, discovery errors, compile failures, or zero runnable tests with `--require-tests`.

Use `--changed` only for local iteration; it cannot detect changes to external fixtures or services.

Planned roadmap items: test-runner `--jobs <N>`, `--timeout <dur>`, `--target=wasm32|browser`, unified single-inventory `--list`/`--emit-harness`, and runner-managed `testing.TempDir()`. (Parallel MIR codegen in `kuda build` uses `--jobs=<N>` or `-j <N>`.)

## 9. Test systems and external boundaries

Colocation applies to integration tests too:

```text
storage/
    recovery.kd
    recovery_test.kd
    recovery_disk_test.kd

cmd/ledgerd/
    main.kd
    startup_test.kd
    replication_test.kd

bench/
    ingestion/
        kuda.toml
        main.kd
```

| Test category | Placement |
| --- | --- |
| Pure function | Beside its implementation |
| Package integration | Beside the package's public operations |
| Disk recovery | Beside storage recovery |
| Server startup and shutdown | Beside the server command |
| Multi-process replication | Beside the command or replication component owning the behavior |
| Cross-target parity | Beside the shared algorithm, using shared vectors |
| Load generator | Dedicated benchmark tool under `bench/` |
| Fault-injection device | Dedicated support tool with its own manifest |

A helper executable invoked by a test (such as a simulated power-cut device) may define `main()`. The assertions and pass/fail verdicts belong in the owning package's `*_test.kd` file.

## 10. Put proofs beside the decisions they prove

Place small proofs in the same file as the decision function they exercise (the current verifier has same-file rules for helper predicates). Place larger standalone formal models in `<topic>_verify.kd` inside the owning package.

```kuda
pkg quorum

func Majority(yes: usize, remaining: usize) -> bool {
    return yes > remaining
}

verify "disjoint groups cannot both have a majority"(
    a: usize, outsideA: usize,
    b: usize, outsideB: usize
) {
    verify.invariant(
        !Majority(a, outsideA) ||
        !Majority(b, outsideB) ||
        a > outsideB ||
        b > outsideA,
        "majorities intersect"
    )
}
```

Placement rules:

- Keep `.protocol` files beside the package whose call ordering they check.
- Keep `verify` blocks out of `*_test.kd` (`KD7021`); normal package verification skips test files.
- Keep executable examples and regression tests in `*_test.kd`.
- Remember that `*_verify.kd` is ordinary package source; verification declarations are omitted from emitted production code.

### State proof scope honestly

Document three things above every substantial proof:

```kuda
// Proves that the batch end cannot pass the durable position.
// Assumes that the supplied durable position is correct.
// Disk persistence and recovery are covered by recovery_disk_test.kd.
```

Use exact claim vocabulary:

| Evidence | Permitted claim |
| --- | --- |
| `kuda check` succeeds | The checked program passes applicable compiler checks. |
| A test passes | The behavior held for the exercised inputs. |
| A block returns `PROVED` | The stated invariant holds within the verifier's model and assumptions. |
| A block returns `UNPROVEN` | The verifier could not establish it (for example, due to overflow risk or unsupported syntax). |
| A block returns `COUNTEREXAMPLE` | The stated property failed in the model (with witness inputs). |
| A protocol check passes | The checked call paths satisfy the modeled protocol. |

Avoid blanket claims such as "SMT proves the system correct." The `v0.26.0+` verifier supports a defined subset of unsigned and signed integer arithmetic (`u8`–`u64`, `usize`, `i8`–`i64`, `isize`), static `@requires`/`@ensures` contracts on top-level non-generic integer/`bool` functions (`COUNTEREXAMPLE` exits `1`; `UNPROVEN` exits `0` by default or `1` with `kuda verify --strict`, `#712`), guarded arithmetic bounds propagation (`if` guards and `!cond || expr` antecedents with compound guarded-term interning), Boolean reasoning, state machines, and modeled filesystem operations. Real storage hardware, arbitrary loops, and general concurrent execution remain outside its scope.

Planned roadmap items: recursive `kuda verify ./...` and broader contract coverage beyond the decidable scalar fragment.

## 11. Give every resource an owner

| Situation | Rule |
| --- | --- |
| Acquire a resource | Register `defer` cleanup immediately after successful acquisition. |
| Borrow a resource | Leave cleanup to the caller/owner. |
| Transfer ownership | Document who closes it and when ownership transfers. |
| Staged construction | Use `errdefer` for rollback before successful return. |
| Durable commit | Check the return error of the call that establishes durability. |
| Reopen a resource | End the original ownership scope before opening again. |
| Many resources | Use a per-iteration scope so open handles stay bounded. |

```kuda
func readSize(path: str) -> !u64 uses /fs:ro {
    let file = fs.open_ro(path)?
    defer fs.close(file)

    return fs.fsize(file)?
}
```

### The `defer` and `assert` rule

**Never make correctness depend on deferred cleanup after an assertion failure.**

A failed native `assert` terminates the process immediately with exit status `70` without unwinding `defer` frames. Treat `assert`, `panic`, and `os.exit` as terminal paths.

Consequences:

- Use `guard`, `fail`, and `?` for expected operational failures.
- Use `assert` for programmer invariants and test expectations.
- For tests that create persistent files, use unique per-test temporary directories (for example including `os.pid()`) and clean them up outside the crashing test process or with `fs.remove_all` before/after runs.
- Complete and check every required flush, checkpoint, or commit before reporting success.
- Do not wrap a fallible operation in `assert` when its failure requires rollback or a structured error response.

## 12. Return errors that callers can handle

See [Idiomatic Kuda §3](IDIOMATIC_KUDA.md#3-enums-match-and-named-errors) for syntax. At the package boundary:

- Return named error enums for conditions callers can distinguish and act on.
- Preserve OS error numbers when callers need them (for example `fs.remove_all` returns `EINVAL` `22` for `""`, `"/"`, `"."`, `".."`).
- Translate errors at the boundary that understands the operation.
- Include the relevant path, operation, or identifier in command diagnostics.
- Report an error once at the appropriate boundary rather than logging and returning it at every layer.
- Keep `os.exit` and exit-status policy in command executables, never in libraries.
- Check fallible imported functions, methods, and runtime calls even where the compiler does not enforce `KD3203`.
- Document partial progress and retry behavior for writes and state transitions.

## 13. Measure performance

Separate correctness tests from benchmarks. In `v0.26.0+`, `kuda test` recognizes `bench` blocks and runs them once without timing them.

For end-to-end flagship measurements, run `kuda run bench/flagship -- /abs/path/to/kuda` (6 live workloads including `examples/lrat --stats` streaming throughput, peak RSS, and live clauses). Until a dedicated `kuda bench` runner ships, put project benchmarks in standalone Kuda programs under `bench/`:

```text
bench/
    indexing/
        kuda.toml
        main.kd
    recovery/
        kuda.toml
        main.kd
```

Record these details with every published measurement:

- Compiler version and optimization flags.
- OS, architecture, and CPU.
- Dataset size, distribution, and seed.
- Warmup and iteration counts.
- Timing boundaries and units (using `clock.mono_ns()`).
- Median and variation across repeated runs.
- Correctness check verifying the computed result.
- Allocation, memory, or I/O measurements when relevant.

Keep setup outside the timed region unless setup itself is under measurement. Use `--facts` and `@assert_fact(allocates == none)` for claimed zero-allocation guarantees; elapsed time alone does not prove zero allocation.

Planned roadmap item: `kuda bench ./...` with warmup, calibration, repeat counts, and JSON output.

## 14. Format, lint, and document the code

- Use the repository's supported compiler version as the formatting authority.
- Format changed `.kd` files with `kuda fmt --check <file.kd>`.
- Run `kuda lint --strict <file.kd>` on affected files (use `kuda fix <file.kd>` to preview conservative `KD7015`/`KD7019` rewrites and missing `main` `uses` proposals).
- Note what `kuda lint --strict` enforces today: `KD7001`, `KD7003`, `KD7004` (`KD7002` is **not** yet enforced by strict lint and requires separate review), unused locals `KD7010`, dead branches `KD7011`, one-spelling rules `KD7015`–`KD7019`, and test layout checks `KD7020` (`func main()` in `*_test.kd`) and `KD7021` (`verify` in `*_test.kd`).
- Document exported behavior, resource ownership, failure modes, supported targets, and hard limits.
- Explain *why* a surprising constraint exists; do not restate declarations in comments.
- Keep repository automation in Kuda (`build.kd`, `scripts/*.kd`).

## 15. Run the release checks

### General Kuda project checklist

- [ ] Changed `.kd` files pass `kuda fmt --check`.
- [ ] Affected files pass `kuda lint --strict`.
- [ ] Every maintained package and command passes `kuda check`.
- [ ] Maintained manifests and locks pass `kuda lock --verify` and `kuda audit`.
- [ ] Required native tests pass (`kuda test --require-tests ./...`).
- [ ] Required `verify` blocks are present and return `PROVED`.
- [ ] Required `.protocol` checks pass.
- [ ] Every supported target builds (`bin`, `wasm32`, `browser`, Selena).
- [ ] Browser and Wasm artifacts run in their target runtimes.
- [ ] Selena shaders and pass graphs pass `kuda selena --check`.
- [ ] Performance-sensitive changes include comparable before/after measurements.
- [ ] No scratch artifacts, generated caches, or machine-specific paths enter git.

### Additional checks for `odvcencio/kuda` itself

```sh
kuda run scripts/check_policy.kd -- origin/main
kuda check kudac
kuda check kudac/standalone
kuda run build.kd -- build
```

Compiler and runtime changes also require the relevant native suites and a byte-identical stage-2/stage-3 self-host build. See [`CONTRIBUTING.md`](../CONTRIBUTING.md) for the full release procedure.

## 16. Prefer and avoid

| Avoid | Prefer |
| --- | --- |
| `tests/search/main.kd` | `search/search_test.kd` |
| `func main()` dispatching assertions in `*_test.kd` | Named `test "..."` blocks (`KD7020`) |
| `verify` blocks inside `*_test.kd` | `verify` beside production code or in `*_verify.kd` (`KD7021`) |
| Numeric failure codes for each expectation | Assertions with observed values |
| A server's permissions in a library manifest | `cmd/server/kuda.toml` |
| `x.browser` imports in shared logic | Browser adapters around portable code |
| One central file of unrelated proofs | Proofs beside their decision functions |
| `assert` for a failed file or DB operation | Propagated errors with `defer`/`errdefer` |
| Shared fixed `/tmp/...` paths in tests | Unique per-test temp dirs cleaned outside crashing process |
| Timing mixed into correctness tests | Reproducible benchmarks under `bench/` |
| A green verify run with missing blocks | Checked proof inventory |
| Repository-specific test discovery scripts | `kuda test ./...` |
