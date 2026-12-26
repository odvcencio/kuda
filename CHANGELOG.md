# Changelog

All notable changes to Kuda (`δ&`) will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.1.0] - 2026-12-26

Initial public release of the Kuda (`δ&`) toolchain, runtime libraries, formal verification stack, self-hosted compiler, and developer/agent tooling.

### Added

- **Language Frontend & Typed MIR (`grammar/`, `ir/`, `frontend/`)**
  - GLR=0 `grammargen` grammar (`grammar/kuda.bin`, `21,119 B`) and `highlights.scm` queries.
  - Parametric generics monomorphization (`Box<T>`, `Either<L, R>`, `pick_max<T>`).
  - Transparent callable `@derive(Eq, Wire, Debug, Json)` MIR synthesis and `@wire(size, align)` layout verification.
  - Plan 9 capability lattice (`uses /path:mode`) with static call-graph enforcement (`KD4201`, `KD4202`).
  - Machine-readable `KDxxxx` diagnostic catalog with coverage tests and native Go fuzz targets.
- **Packages & Embedded Standard Library (`pkg/`, `stdlib/`)**
  - `kuda.toml` multi-file projects, local path dependencies, 3-color DFS import-cycle detection (`KD5001`), and content-addressed `.kuda/cache/` builds.
  - Seven embedded `.kd` standard-library modules: `core`, `decimal`, `plan9`, `scene3d`, `sci`, `web`, and `wire`.
- **Four Backends from One Typed MIR (`emit/`)**
  - `c23` (`emit/c23`): GNU23 C via `ftlc -O3 --facts` producing tiny static zero-dependency ELFs, opt-in zero-alloc Alef concurrency (`par`, `chan<T>`, `alt` over `<pthread.h>` + `<stdatomic.h>`), and Tier-1 Linux `cells` sandboxing (`cellrun/`).
  - `gopkg` (`emit/gopkg`): `CGO_ENABLED=0` dual-mode Go packages pairing `NOSPLIT` Plan 9 `.s` AVX2 leaves (`ftlc -O3`, 5 ABI safety gates) with pure-Go MIR twins for `-race` and cross-compilation.
  - `wasm32` (`emit/wasm32`): freestanding `wasm32` + `simd128` modules with zero WASI, TinyGo, or libc dependencies.
  - `js` (`emit/js`): micro-ES2022 Plan 9 `Fid` capability bridge (`/nav`, `/dom`, `/gpu`), `< 1.5 KiB` managed navigation loader, and tree-shaken async Alef concurrency.
  - `c23parser` (`emit/c23parser`): Stage-2 C23 batch parser verified at `100/100` CST parity against `gotreesitter`.
- **Stage-3 Self-Hosted Compiler (`selfhost/`)**
  - Standalone `3,640`-LOC Kuda compiler written in Kuda (`selfhost/compiler.kd`) reaching a cryptographic Stage-2 == Stage-3 fixed point across both emitted C23 (`218,201 B`) and static x86-64 ELF (`101,312 B`), with `65/65` zero-alloc functions.
- **Web, GPU HAL, Standalone 3D & Scientific/ML (`std/web`, `std/gfx3d`, `scene3d/`, `std/sci`)**
  - Zero-`node_modules` XSS-safe SSR, Signals, `@island`, and `/webmcp.json`.
  - Unified `std140`/`std430`/Metal shader layouts, 6-rule WebGL2 Gather, and `FrameGraph` buffer aliasing.
  - Standalone `scene3d` engine with zero `std/web` dependency supporting pure-Go `CGO_ENABLED=0` Vulkan 1.3 offscreen rendering, Metal MSL specs, and browser WebGPU/WebGL2 parity.
  - Zero-GC `ViewND` tensors, AVX2 `SGEMM`/`DGEMM`/`Q8_0`/FFT/Cholesky/`Philox4x32`, compile-time `@grad` MIR reverse-mode autodiff (`0` allocs across `ftlc` and `wasm32`), and `/gpu` ML compute kernels validated by `naga` and `spirv-val`.
- **Arbiter DSL (`dsl/arbiter/`), Enterprise Legacy Porting (`std/decimal`, `legacy/`), & Verification (`verify/`)**
  - Compiles `.arb` governance policies directly to Kuda `ir.Module` across native C23, `gopkg` AVX2, and freestanding `wasm32` (`7/7` real corpus compatibility, `256/256` bit-identical parity) with TLA+ quiescence and Lean 4 contradiction-freedom proofs.
  - Exact `Dec128`, IBM `COMP-3`, and EBCDIC records plus COBOL and Fortran 90/95 porting via standalone `gotreesitter/grammars/{cobol,fortran}` with `1,200/1,200` differential oracle checks and `gotreesitter/grammars/lean`-validated Lean 4 `.port-receipt.json` receipts.
  - Static interval/diff-logic discharger, TLA+ BFS/Tarjan-SCC exporter, and Lean 4 `.lean` theorem exporter.
- **CLI, LSP 3.17, Editors, MCP Server & Supply-Chain Attestation (`cmd/kuda`, `lsp/`, `editors/`, `mcp/`, `attest/`)**
  - `kuda` CLI subcommands: `new`, `init`, `doctor`, `check`, `build`, `run`, `test`, `doc`, `cell-run`, `scene-render`, `web-build`, `verify`, `arb`, `bootstrap`, `port`, `emit-c23-parser`.
  - Full LSP 3.17 server with hover, completion, references, rename, formatting, code actions, semantic tokens, inlay hints, signature help, and workspace symbols, plus VS Code, Neovim, and Zed configs.
  - Zero-dependency MCP `2025-03-26` stdio server (`mcp/`) exposing Kuda compiler, verification, Arbiter, legacy-port, and diagnostic tools, resources, and prompts.
  - SLSA v1.0 / in-toto provenance, CycloneDX 1.5 SBOM generation, reproducible-build checks, and ELF/WASM/JS/GoPkg hardening auditors (`attest/`).
- **Pre-Public Release Hygiene**
  - MIT `LICENSE`, `SECURITY.md`, `CONTRIBUTING.md`, `CHANGELOG.md`.
  - Standardized all diagnostic codes and emitted C23/WASM runtime symbol prefixes to `KDxxxx` / `kd_` / `_kd_` / `__kd_` / `KD_`.
  - Removed host-specific absolute paths in favor of portable env-var / `PATH` / user-home discovery.
