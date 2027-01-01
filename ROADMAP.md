# Kuda roadmap

This page says what is planned for Kuda and which version shipped what. The [changelog](CHANGELOG.md) has the details of each version, and the [language specification](docs/SPEC.md) describes the language as it is.

## Formalized path to `v0.30.0` (Freeze / RC)

The pre-`v1.0` course moves Kuda through four milestones toward a frozen `v0.30.0` release candidate. Each milestone names concrete deliverables and exits only on measured verification.

### Milestone 1 (`v0.25.0`) — Zero rough edges & multi-OS host toolchain

- [x] **Compiler, bounds, and I/O fixes (`#609`):** resolved MIR, bounds-checking, and runtime I/O issues surfaced in real workloads.
- [x] **Sandboxed test execution (`#620`):** added `kuda test --cell` so test suites can run inside sealed worker isolation on Linux.
- [x] **Linux desktop input & resize (`#560`):** added Linux gamepad support and live X11 window resize handling in the native window runtime.
- [x] **Embedded-asset tests (`#629`):** added `kuda test --embed` so `@embed_bytes` tests run directly without manual wrapper harnesses.
- [ ] **Full non-`main` `uses` enforcement:** close remaining capability-checking gaps beyond currently enforced declared non-`main` `uses` rows (`kudac/standalone/authority.kd`), including transitive and undeclared library/helper boundaries.
- [x] **Explicit `Vec<T, N>` on `wasm32` `simd128` (`#631`):** lowered explicit SIMD vector types directly to WebAssembly `0xfd` `simd128` instructions.
- [ ] **Close remaining `KD2415` paper cuts:** eliminate remaining false positives and rough edges around `KD2415`.
- [ ] **First-class native host compilers:** ship native `darwin/arm64` and `windows/amd64` host compiler releases with self-host fixed-point receipts alongside `linux/amd64` (`scripts/package_selfhost_native.kd --all-platforms` packages all four targets with verified headers and checksums; native macOS/Windows runner receipts pending).

### Milestone 2 (`v0.26.0`) — Instant builds & clean ecosystem consolidation

- **On-demand library parsing and codegen:** parse and emit only the library code reachable from the target program.
- **Parallel per-function MIR codegen:** compile independent MIR functions concurrently across host cores.
- **Content-addressed per-function machine-code cache:** target under 25 ms incremental rebuilds on unchanged functions.
- **Physical 3D consolidation:** keep 100% of 3D rendering in Kuda (`std.selena`, `std.render`, `std.scene`, `std.scene3d`, `std.camera`, `std.color`, `std.gpu`, `std.window`, `std.mtlx`, `std.usda`, `std.stage`, `std.studio`, `std.keyframes`, and `stdlib/browser/*`) and 100% of web framework utilities in [Shimu](https://github.com/odvcencio/shimu).
- **Cross-package LSP rename & `kuda fix`:** add workspace-aware symbol renaming in the LSP server and automated remediation in `kuda fix`.

### Milestone 3 (`v0.27.0`–`v0.28.0`) — Proof-carrying computing, portable `@kernel` & native `@grad`

- **Enforced `@requires` / `@ensures`:** carry preconditions and postconditions through checking and verification, refusing incomplete proofs explicitly.
- **Complete offline `kuda verify-receipt`:** bind the executable, seal manifest, `--facts` report, proof digests, and ML-DSA-65 signature into one offline check that rejects any modified artifact.
- **Wycheproof & differential crypto harness:** continuously test `std.tls`, `std.mldsa`, and `std.ec` against Wycheproof vectors and independent reference implementations.
- **Portable `@kernel`:** compare typed `@kernel` execution across PTX, Metal, Vulkan, and WebGPU against a scalar reference on real hardware.
- **MIR-lowered `@grad` & `Interval64` certificates:** lower differentiable `@grad` rules on MIR and verify outward-rounded `Interval64` enclosures against exact reference values on `amd64` and `arm64`, keeping reassociation and contraction out of strict calculations.
- **Reproducible one-command flagship suite:** ship a single command that reproduces benchmarks and proof artifacts (including the [streaming LRAT checker](examples/lrat/README.md) with binary size, peak RSS, bytes/s, and live clause limits).

### Milestone 4 (`v0.30.0` RC Freeze → `v1.0.0` Held)

- **Contract freeze:** freeze [`docs/SPEC.md`](docs/SPEC.md), `kuda.toml`/`kuda.lock`, `KDxxxx` diagnostic codes, the capability grammar, the receipt wire schema, and Tier-1 `std.*` APIs.
- **Day-1 distribution:** publish signed multi-platform releases, Homebrew, winget, `.deb`, and `FROM scratch` sealed container packages, plus packaged IDE LSP extensions.
- **External beta sign-off:** gather sustained external beta usage and fix regressions before considering `v1.0.0`.

## Planned: `v1.0.0`, held

`v1.0.0` is a promise of stability, so it is held on purpose until all three of these are true:

- Kuda has users outside the project.
- Applications written in Kuda run reliably in production on its platforms.
- The maintainer signs it off.

Until those criteria and the `v0.30.0` contract freeze are met, versions remain `v0.x.y`, and a new release can change the language.

## Shipped

Each line names what that version added and the repository still has.

| Version | Main additions |
| --- | --- |
| `main` (post-`v0.24.2`) | Native desktop Vulkan/Metal/direct display (`--direct-display`, `gpu.present_capture_spirv`, `KUDA_MOUSE_DEVICE`, `KUDA_VULKAN_DEVICE`, Windows `proc.start_pipes` & local Unix stream sockets, cell helper fd cleanup & DNS-over-TCP fallback), `std.window`/`std.cell`/`std.evdev`/`std.camera`, browser OpenPBR & path-tracing suite (panorama/daylight sky, brushed grain/anisotropy, projected & relief decals, per-instance UV atlases, box occlusion, ambient visibility bake, bounded caustics, SSR, film LUT, lens diffusion/halation, height fog, area & shadowed spotlights, shutter exposure, `film.temporal` TAA/settle, scrambled Sobol sampling, guided stills, high-res banded captures, thin glass panes, mixed tile sizes, size-indexed decal visibility, `std.water`), and the 46-chapter Shimu-powered handbook site |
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
