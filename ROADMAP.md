# Kuda (`δ&`) Public Roadmap

High-level milestone plan from `v0.5.0` to `v1.0.0`. For the canonical language specification, see [`docs/SPEC.md`](docs/SPEC.md); for shipped release details, see [`CHANGELOG.md`](CHANGELOG.md); for verified numbers, see [`BENCHMARKS.md`](BENCHMARKS.md).

## Milestones

| Version | Focus | Status |
| --- | --- | --- |
| `v0.5.0` | Zero-GC core, multi-platform backends, verified `.kdm`, `scene3d`, Eos & TurboQuant, single-file self-hosting | Shipped |
| `v0.6.0` | Systems, safety, and verification leapfrogs (`traits`, `linear`, `T ! E`, `audit`, `.kdmod`, `miri`, `--sim`, `freestanding`, `netplay`, `media`, `collections`) | Shipped |
| `v0.7.0` | Multi-file full-language self-hosting compiler (`kudac`) | Next |
| `v0.8.0`–`v0.9.0` | Native pure-Kuda CLI, verifier, package manager, and servers | Planned |
| `v1.0.0` | Zero-Go bootstrap from an auditable `stage0.c` seed & stability guarantee | Planned |

## `v0.5.0` — Shipped Foundation

- `GLR=0` grammar (`grammar/kuda.bin`), `[CONST]T` arrays, inherent receiver methods (`&T` / `&mut T` / `T`), `alt timeout(dur)`, `@fsm`/`@transition`, `@grad` reverse-mode autodiff, `@wire` byte layouts, physical units, and Plan 9 `uses` capability rows.
- Pure Typed MIR optimizer (`ir/opt.go`), 6 native C23 targets (`ftlc`, `zig cc`, `clang`, `gcc`), 9 zero-C portable targets, dual-mode `CGO_ENABLED=0` `gopkg` AVX2, freestanding `wasm32+simd128`, and hardened ES2022 `Fid` bridges.
- Formally verified zero-VDOM `.kdm` markup, multi-route `dev`/`serve`, standalone `scene3d` (Vulkan 1.3 / Metal / WebGPU), Eos-over-Kuda (6 targets) + TurboQuant, Arbiter DSL, SLSA v1.0 / CycloneDX 1.5 attestations, LSP 3.17, MCP server, `kuda lint`, `[workspace]` + `kuda.lock`, and a single-file Stage-3 self-hosted compiler (`selfhost/compiler.kd`).

## `v0.6.0` — Shipped Systems & Verification Leapfrogs

- **Proof-guided optimization (`--proof-opt`)**: Static contract/interval proofs feed directly into Typed MIR bounds-, div0-, and overflow-check elimination, stamped into `.kdreceipt.json`.
- **Supply-chain capability firewall (`kuda audit`, `kuda mod pack|verify`)**: `kuda.lock` v2 pins effective `uses`, `/unsafe:{raw,ffi,mmio,asm}`, `@budget`, and `@shareable` ceilings (`KD4305`/`KD4306`); Ed25519-signed build-script-free `.kdmod` archives reject `build.rs` and ambient init.
- **Stronger types without lifetimes**: Static `trait`s + bounded generics + coherent `@specialize`, `linear` types with deterministic idempotent LIFO `drop`, typestate `@fsm` handles, unboxed `T ! (A | B)` error unions with `?` widening, `@no_panic` proofs, `const` generics, dimensional `@unit` algebra, and `@wire @bits(N)` bitfields with synthesized `validate_view`.
- **Verification, debugging & repair**: Deterministic simulation testing (`kuda test --sim`, `kdv1_` replay tokens, `KD8004`), Typed MIR UB interpreter (`kuda miri`, `KD8001`/`KD8002`), cancellation-safe `alt` checks (`KD3105`), loop-fuel WCET bounds (`KD8005`/`KD8006`), and structured `kuda fix` AutoFix guidance.
- **Freestanding runtime, fibers, ABI, CAS & stdlib**: `--profile freestanding` zero-libc ELFs (`704 B` `ftlc` / `dt_needed=0`), uncolored budgeted M:N cooperative fibers (`10,000` fibers in `8,704 B` zero-alloc), sealed polyglot ABI headers (`--emit-abi=c,ts,py,lean`), function-level content-addressed caching (`pkg/cas.go`), and 3 new pure-Kuda stdlib modules (`collections`, `netplay` + WebRTC bridge, `media` + WebCodecs bridge) — **`11` embedded stdlib modules**, **`98/98` diagnostic docs**, **`21` MCP tools**.

## `v0.7.0` — Multi-File Full-Language Self-Hosting (`kudac`)

- Expand the self-hosted Kuda compiler beyond the single-file `selfhost/compiler.kd` subset to the full language: `kuda.toml` workspaces, module imports, `std::*`, generics, `trait`s, `linear`/typestate `@fsm`, `T ! E`, Alef `par`/`chan`/`alt`, `.kdm` markup, and Typed MIR optimization.
- Gate every backend (`c23`, `wasm32`, `gopkg`, `portable`) on differential parity against the Go bootstrap compiler and cryptographic Stage-2 == Stage-3 fixed-point equality.

## `v0.8.0`–`v0.9.0` — Native Kuda Toolchain

- Port the remaining host tooling incrementally to compiled pure-Kuda binaries: `fmt`, `lint`, `check`, `test`, `pkg`/`lock`/`audit`, `verify`, `doc`, `acid`, `lsp`, `mcp`, `dev`/`serve`, and supply-chain attestation.
- Validate every ported command against the Go oracle on diagnostics, receipts, binary audits, latency, and peak RSS across Linux, macOS, and Windows.

## `v1.0.0` — Zero-Go Bootstrap & Stability Guarantee

- Bootstrap `kudac` from a minimal, human-auditable `stage0.c` seed with no Go compiler required in the build environment.
- Pass Diverse Double-Compiling verification across independent C23 compilers (`ftlc`, `gcc`, `clang`) producing bit-identical `kudac` stages.
- Freeze the `v1.0` `docs/SPEC.md` language contract, `.kdreceipt.json` / `kuda.lock` schemas, and signed multi-platform releases.

## Guiding Principles

- **Zero ambient authority**: Every external effect is an explicit Plan 9 capability path in `uses`.
- **Deterministic memory without GC or lifetime annotations**: Value semantics, lexical arenas, second-class borrows, and `linear` handles.
- **Zero `node_modules` and zero CGo**: Lean, offline-verifiable toolchains and tiny freestanding artifacts.
- **One Typed MIR**: Consistency across native C23, portable targets, Go packages, `wasm32`, JS bridges, and formal verification.
