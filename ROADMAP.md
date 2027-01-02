# Kuda roadmap

This page says what is planned for Kuda and which version shipped what. The [changelog](CHANGELOG.md) has the details of each version, and the [language specification](docs/SPEC.md) describes the language as it is.

## Formalized path to `v0.30.0` (Freeze / RC)

The pre-`v1.0` course moves Kuda through four milestones toward a frozen `v0.30.0` release candidate. Each milestone names concrete deliverables and exits only on measured verification.

### Milestone 1 (`v0.25.0`) — Zero rough edges & multi-OS host toolchain

- [x] **Compiler, bounds, and I/O fixes (`#609`):** resolved MIR, bounds-checking, and runtime I/O issues surfaced in real workloads.
- [x] **Sandboxed test execution (`#620`):** added `kuda test --cell` so test suites can run inside sealed worker isolation on Linux.
- [x] **Linux desktop input & resize (`#560`):** added Linux gamepad support and live X11 window resize handling in the native window runtime.
- [x] **Embedded-asset tests (`#629`):** added `kuda test --embed` so `@embed_bytes` tests run directly without manual wrapper harnesses.
- [x] **Full non-`main` `uses` enforcement (`#715`):** removed the `declHasUses` bypass in `kudac/standalone/{authority,cap,through}.kd` and `kudac/sema.kd`, annotated 1,649 helper signatures across 148 files with minimal `uses` rows (`KD4201` on missing declarations, `KD4202` allowlists preserved), and added 9 direct/transitive/callback regression tests in `test_kudac_cap` (65/65).
- [x] **Explicit `Vec<T, N>` on `wasm32` `simd128` (`#631`):** lowered explicit SIMD vector types directly to WebAssembly `0xfd` `simd128` instructions.
- [x] **Close remaining `KD2415` paper cuts (`#712`):** enriched `KD2415` messages with offending call/identifier/SIMD operator details and removed the stale alternate-toolchain hint from `kuda explain-error KD2415`.
- [x] **First-class native host compilers (`#711`, `#716`, `#724`, `#726`):** live 5/5 green multi-OS GitHub Actions CI verifying native self-host fixed-point builds on `linux/amd64` (`ubuntu-24.04`), `linux/arm64` (`ubuntu-24.04-arm`), `darwin/arm64` (`macos-15`), and `windows/amd64` (`windows-latest`), plus Windows `PEImports` overlap fix (`#716`) and Windows `amd64` MIR codegen (`#726`).

### Milestone 2 (`v0.26.0`) — Instant builds & clean ecosystem consolidation

- [x] **On-demand library/stdlib checking (`#719`), multi-OS `.kfc`/`--jobs` (`#718`, `#726`) & warm `kuda daemon` (`#720`, `#725`):** lazy checking for bundled `std.*`/`x.*` libraries (`4.1×–4.3×` faster cold total on `std.render`/`std.selena`, bit-exact), `KDFN1`/`.kfc` + `--jobs=<N>` across all four targets (`linux/amd64`, `linux/arm64`, `darwin/arm64`, and `windows/amd64` with Windows MIR codegen in `#726`, bit-exact), and `kuda daemon start|stop|status` CoW fork server (`SO_PEERCRED`, suite #108, pre-warmed `2.4×–2.7×` faster cached builds in `#725`).
- [x] **Compile-time cache & lookup speedups (`#645`):** accelerated bundle cache checks, method indexing, source loading, and lex/norm loops in `kudac/standalone`.
- [x] **Parallel per-function MIR codegen (`#675`):** `--jobs=<N>` / `-j <N>` / `KUDA_JOBS=<N>` compiles independent MIR functions across forked Linux CoW workers via anonymous `memfd_create` `KDFN1` streams, splicing in canonical order with bit-exact parity (`--jobs=1` == `--jobs=4` == `--jobs=8`; `1.59×` codegen / `1.17×` total self-compile speedup at `--jobs=8` on `44effcee`).
- [x] **Content-addressed per-function machine-code cache (`#669`, `#718`, `#726`):** `$KUDA_CACHE/fn-v1/<project-hash>.kfc` (`KDFN1` blobs across all 4 targets: `linux/amd64`, `linux/arm64`, `darwin/arm64`, and `windows/amd64`; bit-exact vs `--no-cache` and `--jobs=1 == --jobs=4`; `ios` replay pending).
- [x] **Physical 3D consolidation:** keep 100% of 3D rendering in Kuda (`std.selena`, `std.render`, `std.scene`, `std.scene3d`, `std.camera`, `std.color`, `std.gpu`, `std.window`, `std.mtlx`, `std.usda`, `std.stage`, `std.studio`, `std.keyframes`, and `stdlib/browser/*`) and 100% of web framework utilities in [Shimu](https://github.com/odvcencio/shimu).
- [x] **Cross-package LSP rename & `kuda fix` (`#638`):** added workspace-aware rename/references in `kuda lsp` and conservative `KD7015`/`KD7019` auto-remediation in `kuda fix`.

### Milestone 3 (`v0.27.0`–`v0.28.0`) — Proof-carrying computing, portable `@kernel` & native `@grad`

- [x] **Enforced `@requires` / `@ensures` (decidable scalar fragment, `#640`):** `kuda verify` statically checks preconditions and postconditions on top-level non-generic integer/`bool` functions (`COUNTEREXAMPLE` exits `1`).
- [x] **Fail-closed contract proofs via `kuda verify --strict` (`#712`):** `--strict` exits `1` on any `UNPROVEN` obligation (including locked `kuda.toml` manifests), emits seal-compatible `"status":"FAIL"`/`"PROVED"` JSON, and serializes `div_non_zero`/`slice_bounds` details under `contracts` in MCP `kuda_verify` (`@no_panic` findings remain under `violations`). Default non-strict exit `0` remains preserved for unproven preconditions and postconditions.
- [x] **Offline `kuda verify-receipt` proof binding (`#644`, `#654`):** reads the embedded `.kuda.seal` receipt and binds the executable, optional `--facts` report, optional `--proof` verdict digest (`proof_sha256`), and optional ML-DSA-65 signature (does not authenticate the separate `.seal.json` file). `#654` unified 4-file staging in `output.kd` (renaming sidecars before the executable), rejected input/self-proof collisions, and extended stale `.proof.json` cleanup to `buildKernel()`.
- [x] **RFC/NIST/FIPS/Wycheproof-derived crypto harnesses (`#636`, `#642`, `#648`):** added five `stdlib/*_vectors_test.kd` suites (`aead`, `x25519`, `ec`, `mldsa`, `tls`) wired through `scripts/test_kudac_crypto_vectors.kd` in `scripts/run_suites.kd` and `scripts/package_selfhost_native.kd`; `#642` resolved the pre-existing `KD3002` borrows in `stdlib/ec.kd` and `stdlib/tls.kd`.
- [x] **Differential crypto testing & official Project Wycheproof corpus (`#723`):** `scripts/test_kudac_wycheproof.kd` (`1,977 / 1,977` vectors from `C2SP/wycheproof` `cb2308fa`) and `scripts/test_kudac_crypto_diff.kd` (`168 / 168` OpenSSL 3.0.13 differential checks), wired into `scripts/run_suites.kd` and `scripts/package_selfhost_native.kd`.
- [x] **Portable cross-GPU `@kernel` codegen (`#668`):** `kudac/emit_kernel.kd` compiles pure pointwise `@kernel` functions to `--target=ptx|wgsl|metal|spirv` (Vulkan 1.3 binary SPIR-V validated with `spirv-val` and `naga`) alongside native CPU scalar reference execution from the exact same `.kd` file. Real GPU hardware dispatch parity remains pending.
- [x] **MIR-lowered `@grad` reverse-mode SSA AD (`#670`):** compile-time `@grad_of` and `@value_and_grad` lowering on MIR (`GLR=0`, `f32`/`f64`, arity `1..8`, single-block & DAG multi-block control flow, nested `@grad`, `KD2602` fail-closed diagnostics, `@realtime(alloc = 0)` compatible). Native `arm64`/`darwin`/`windows` execution of `test_kudac_grad.kd` remains pending.
- [x] **`Interval64` exact-reference certification (`#713`):** certified outward-rounded `IvExp`/`IvLog`/`IvSin`/`IvCos`/`IvPowInt`/`IvPow` with 120-digit exact-reference tables (110 cases, gap-free ULP bounds, `linux/arm64` ELF64 cross-build verified; native ARM64 execution pending CI).
- [x] **Reproducible one-command flagship suite (`#643`):** shipped `bench/flagship` (`kuda run bench/flagship -- /abs/path/to/kuda`) measuring six live workloads including the sealed [streaming LRAT checker](examples/lrat/README.md) (binary size `< 200 KiB`, receipt check, valid/invalid exits), verified bounds + `wasm32` builds, crypto microbenchmarks, and Selena shader compilation.
- [x] **LRAT peak RSS, throughput, and live-clause limits in flagship suite (`#713`):** `examples/lrat --stats` and `bench/flagship` Workload 3 stream a 4.57 MB deterministic proof reporting peak RSS (`4,728 KiB`), throughput (`205.46 MB/s`), and peak live clauses (`65,540 / 262,144`).

### Milestone 4 (`v0.30.0` RC Freeze → `v1.0.0` Held)

- [ ] **Contract freeze:** stabilize [`docs/SPEC.md`](docs/SPEC.md#9-release-candidate-contract-baseline-targeting-v0300) into the formal `v0.30.0` RC contract (baseline established in `v0.25.0`, covering `grammar/kuda.rules`, `kuda.toml`/`kuda.lock`, `KDxxxx` diagnostic codes, the `uses /path:mode` capability grammar, the `kuda-seal-1` + `--facts` + `.proof.json` receipt wire schema, and Tier-1 `std.*` modules).
- [x] **110/110 green release suites (`#648`, `#668`, `#669`, `#670`, `#675`, `#720`, `#723`):** all 110 suites in `scripts/run_suites.kd` green (including `test_kudac_crypto_vectors`, `test_kudac_wycheproof`, `test_kudac_crypto_diff`, `test_kudac_kernel`, `test_kudac_fn_cache`, `test_kudac_grad`, `test_kudac_mir_parallel`, and `test_kudac_daemon`).
- [ ] **Third-party human crypto audit:** independent external human cryptographic review of `std.tls`, `std.mldsa`, `std.ec`, `std.pqc`, and `std.mesh`.
- [x] **Day-1 distribution automation (`#637`, `#709`, `#724`):** pure-Kuda `--all-platforms` tarballs + `kuda-selfhost-windows-amd64.zip` (`#724`), Debian `.deb` packages via `scripts/package_dist.kd` (`dpkg-deb` verified), Homebrew formula, WinGet 1.6 `.zip` manifests, and `Dockerfile.scratch` wired into `release.yml` (VS Code/Zed `0.26.0` editor configs verified by `scripts/package_dist.kd --verify`). External store/tap submissions and code-signing keys remain follow-up operational steps.
- [ ] **External beta sign-off:** gather sustained external beta usage and fix regressions before considering `v1.0.0`.

## Planned: `v1.0.0`, held

`v1.0.0` is a promise of stability, so it is held on purpose until all three of these are true:

- Kuda has users outside the project.
- Applications written in Kuda run reliably in production on its platforms.
- The maintainer signs it off.

Until those criteria and the `v0.30.0` contract freeze are met, versions remain `v0.x.y`, and a new release can change the language.

## Release history

Each line names what that version added and the repository still has.

| Version | Main additions |
| --- | --- |
| `v0.26.1` | WebGPU pass profiling (`std.gpu.pprof` + `kuda pprof top --focus`, `#733`, `#734`), batched `std.water.stepBatch` (`#732`), expanded the live 1440p WebGPU benchmarks from two to five (`#730`: added Whitecaps, Cut Glass, and Tidal Lock alongside Dock 07 and High Pass), Dock 07 browser alloc & early-callback fixes (`#728`, `#731`), `test_kudac_cell.kd` `SIGPIPE=SIG_IGN` stdin redirection fix (`#729`), core `docs/` & embedded `apidoc`/`idioms`/`style` alignment (`#735`), 49-chapter site handbook (`#736`), and upgraded site with `/benchmarks` nav, `verify-strict`/`facts` playground modes, and 16 presets (`#737`) |
| `v0.26.0` | **5/5 green multi-OS native CI** (`#711`, `#716`, `#724`: `linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64`), **110/110** green release suites, full non-`main` `uses` enforcement (`#715`, 1,649 signatures / 148 files), `kuda verify --strict` + MCP `contracts` details + `KD2415` polish (`#712`), official Project Wycheproof (`1,977/1,977`) & OpenSSL 3.0.13 differential crypto oracle (`168/168`) (`#723`), Windows `amd64` MIR codegen (`97.6%`) & full 4-target `.kfc`/`--jobs` bit-exact parity (`#718`, `#726`), on-demand bundled stdlib checking (`#719`, `4.1×–4.3×` cold speedup on `std.render`/`std.selena`), warm CoW `kuda daemon` (`#720`, `#725`, `2.4×–2.7×` faster warm builds + cache-key poisoning fix), pure-Kuda `.deb`/`.zip`/Homebrew/WinGet 1.6/`Dockerfile.scratch` packager (`#709`, `#724`), Windows `readlink` (`sys_89`) & Vulkan/Metal `@kernel` dispatch parity (`#714`), certified `Interval64` transcendentals + LRAT flagship RSS/throughput/live-clause metrics (`#713`), `--wayland-display` pure-GPU Wayland WSI (`#722`), Dock 07 alloc fix (`#717`), and polished [`docs/SPEC.md`](docs/SPEC.md#9-release-candidate-contract-baseline-targeting-v0300) §9 RC baseline |
| `v0.25.0` | [`docs/SPEC.md`](docs/SPEC.md#9-release-candidate-contract-baseline-targeting-v0300) contract baseline (targeting `v0.30.0` freeze), 59 registered `std.*` modules (plus 7 `--browser=` modules), **107/107** green release suites, Waves A–E hardening (`#702`–`#706`: verifier/sema/Metal `KD3405`, output rollback/symlinks/`@constant_time`/AD/cache/workers, LSP/MCP/`fmt`/CLI/KDM, ML-DSA/TLS clearing/9P/HTTP/HTTPS/cell/intervals, portable `@kernel` descriptor/bounds/load guarding), parallel per-function MIR codegen (`#675`, `--jobs=<N>`), content-addressed `KDFN1`/`.kfc` per-function machine-code cache (`#669`, 5 ms codegen / 24 ms median wall 1-fn rebuild), MIR-lowered `@grad` reverse-mode SSA AD (`#670`), portable cross-GPU `@kernel` (`#668`, `ptx`/`wgsl`/`metal`/`spirv`), Selena/math/lexer/`fmt -w` polish (`#653`), `std.textlayout.ParseFontFace` (`#667`), `--proof`/`--require-proof` proof-carrying receipts (`#644`, 4-file staging `#654`), static `@requires`/`@ensures` (`#640`), RFC/NIST/FIPS/Wycheproof-derived crypto vector suites (`#636`, `#642`, `#648`), `bench/flagship` (`#643`), `kuda test --cell`/`--embed` (`#620`, `#629`), `kuda fix` + workspace LSP rename/references (`#638`), `--all-platforms` packager (`#637`), `Vec<T,N>` `wasm32` `simd128` (`#631`), `clock.unix_sec() -> i64` (`#635`), MIR/runtime optimizations (`#609`, `#645`), Linux gamepad & X11 resize (`#560`), native desktop Vulkan/Metal/direct display & pinned desktop cells, browser OpenPBR & 1440p streamed terrain suite (`#632`–`#634`, `#639`, `#641`, `#646`, `#647`, `#649`, `#650`, `#652`, `#658`–`#666`, `#671`–`#696`, `#699`–`#701`, `High Pass`, `Dock 07`, 4 MiB browser modules `#690`, `std.water`), and the 46-chapter Shimu-powered handbook site |
| `v0.24.2` | `kuda verify` guarded-term interning fix in `kudac/verify_blocks.kd` allowing matching `guarded` state on compound arithmetic nodes while keeping singleton equality in `vb_same` restricted to unguarded `VBNumber` terms |
| `v0.24.1` | `kuda verify` guard-scoped compound bounds and interning soundness fixes (`kudac/verify_finite.kd`, `kudac/verify_blocks.kd`) |
| `v0.24.0` | `docs/KUDA_STYLE_GUIDE.md` + offline `kuda style`, Go-style `kuda test ./...` & `KD7020`/`KD7021`, zero-arg `||` lambdas, `net.local_addr`/`fs.remove_all`/`os.arg`, signed `kuda verify` + guarded arithmetic, and browser/wasm32/`scan_package`/`CapGpuCtl` dogfood fixes |
| `v0.23.0` | Deep CGI `std.render` engine (`envmap`, `volume_transport`, `guiding`, `gpu_scene`, `pipeline`, OpenEXR 2.0+, Naga WGSL), `gpu.dispatch_spirv` stub + Vulkan override, `--target=wasm32` zero-import `std.text`/`std.json`, selective imports (with aliases, constant-only imports, local shadowing), and full `T ! E` / `void ! E` error-union lowering (`std.json.ReadU64`) |
| `v0.22.0` | Wave 2 FTLC + MIR overdrive (signed magic div, AVX2+FMA dot/SIMD, self-TCO, `gtsv3raw` cache, PGO-in-MIR), whole-codebase idiomatic Kuda pass (280 `.kd` files, `mir_loops.kd` refactor), flat `lw_match`, zero `kuda lint` overflows, `--strict` `KD7019`, hardened `IDIOMATIC_KUDA.md`, doubled `.bss` capacity tables (`image`/`library` 32 MiB, `tokens` 4M, `decls`/`funcs` 65k), early/bundle/per-package check caches |
| `v0.21.0` | FTLC MIR overdrive (`--time`/`--diff-opt`/`--facts`, `proc.cell_seccomp`, `proc.cell_overlay`), `mem.map_rw`/`mem.unmap`, 16 MiB bundled sources, first-class `/factotum` + Vault Shamir/Transit, RFC 8446 hybrid PQ mTLS 1.3 (`X25519MLKEM768`) + `std.mesh`, `--target=webgpu` Selena graphs, promoted `x.*` stdlib, RFC 9110 HTTP status texts |
| `v0.20.0` | Programs for Windows, iPhone and iPad, `--target=browser`, tuples, enums with data, function values and closures, number formats and `format`, `impl` blocks, post-quantum key exchange in `std.tls`, `kuda lock` and `kuda audit` |
| `v0.19.0` | Selena shaders in the compiler (`kuda selena`) with tools for ray tracing, `x.font` (now in `std.textlayout`) and `kuda font` with variable fonts and WOFF 2.0, `std.base64` and `std.url`, processes with pipes, Unix sockets |
| `v0.18.0` | Tasks and networking on macOS, `--io=uring`, `--mir`, compiled PTX kernels, `kuda get` without Git, JSON, XML, TOML, CSV and CBOR modules, `@derive` |
| `v0.17.0` | CPU profiles, `kuda cell-run`, a TLS 1.3 client, module versions by commit, `kuda idioms`, `verify` blocks |
| `v0.16.0` | The compiler written in Kuda as the only compiler; no Go, Makefiles or shell scripts in the repository |
| `v0.14.0` | `std.http`, and imports by module path |
| `v0.13.0` | `build.kd` and `scripts/*.kd`, merge by declaration, versioned and private modules |
| `v0.12.0` | Direct native code, `kuda api`, `kuda doc`, `proc.run` |
| `v0.11.0` | `i128` and `u128`, const generics, SIMD vectors, closures and tuples, error sets, `capability` types, `@realtime` |
| `v0.10.0` | Export by capital letter, multi-line strings, grouped declarations, `internal/` packages, TCP and file operations |
| `v0.9.0` | `std.text`, `std.json`, `std.path`, and the first editor and agent servers written in Kuda |
| `v0.8.0` | Today's syntax (`func`, `guard`, `??`, string interpolation), scripts that start with `#!` |
| `v0.7.0` | The compiler library `kudac`, written in Kuda, and `std.crypto`, `std.math3d`, `std.pqc` |
| `v0.6.0` | Traits, `linear` types, `T ! E`, units, `@no_panic`, `std.collections` |
| `v0.5.0` | `kuda lint`, and a grammar without ambiguities |
| `v0.4.0` | `@fsm`, `par`, atomics, `@budget`, file, clock and random operations |
| `v0.1.0`–`v0.3.0` | The language with its capabilities, and the first packages, targets and editor support |

Versions up to `v0.15.1` came with an earlier compiler, written in Go. Its source is at the Git tag `bootstrap-go-archive`.

## Principles

- **No hidden authority.** Every outside effect is a capability after `uses`.
- **Memory without a garbage collector or lifetime annotations.** Values, arenas with a scope, borrows that cannot escape, and `linear` handles.
- **Small programs and few tools.** No C compiler, no linker and no `node_modules`.
- **One language for every target.** Native code, WebAssembly, Go files and GPU kernels come from the same checked source.
