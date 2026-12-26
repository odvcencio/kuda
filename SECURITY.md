# Security Policy

## Reporting a Vulnerability

If you discover a security vulnerability in Kuda (`δ&`), its compiler backends, capability checker, sandbox runner, LSP server, or MCP server, **please do not open a public GitHub issue**.

Instead, report it privately via **GitHub Security Advisories** (`https://github.com/odvcencio/kuda/security/advisories/new`).

Include as much of the following as practical:

- Affected commit SHA or release tag and target backend (`c23`, `gopkg`, `wasm32`, `js`, `cellrun`, `lsp`, `mcp`, or `selfhost`).
- Minimal `.kd`, `.arb`, or `kuda.toml` reproducer and exact command invoked.
- Expected vs. observed security boundary behavior (e.g. capability escape, sandbox bypass, unexpected allocation/syscall, or parser/emitter crash).
- Impact assessment and whether a workaround exists.

### Disclosure Timeline

- **Initial acknowledgment**: within 3 business days.
- **Triage & severity assessment**: within 7 business days.
- **Fix & coordinated disclosure**: targeted within 30 days for high/critical issues, with credit in the advisory and `CHANGELOG.md` if desired.

## Threat Model & Security Boundaries

Kuda enforces defense-in-depth from language syntax through emitted artifact execution:

1. **Plan 9 Capability Lattice (`uses /path:mode`)**
   - Every function's side effects are statically tracked across the call graph (`check/`, `frontend/`, `pkg/`).
   - Missing capability declarations emit `KD4201`; exceeding project `[capabilities]` in `kuda.toml` emits `KD4202`.
   - Capability bindings narrow monotonically and are emitted verbatim into C23 sandbox tables, GoPkg metadata, and JS `Fid` bridges.

2. **Sandbox Execution Tiers (`cellrun/` + `cells`)**
   - **Tier 1 (Default Linux Cell)**: Namespaces (`CLONE_NEWUSER`, `CLONE_NEWPID`, `CLONE_NEWNET`, `CLONE_NEWNS`), Landlock filesystem restrictions, 52-instruction x86-64 Seccomp-BPF syscall allowlist, `overlayfs` isolation, and Plan 9 `9P2000.L` (`cap9p`) capability mounts. Tier 1 shares the host Linux kernel; it is designed to isolate trusted/semi-trusted zero-dependency payloads, not to replace hardware virtualization against hostile kernel exploits.
   - **Tier 2 (KVM / MicroVM Boundary)**: Recommended whenever running mutually untrusted code or workloads requiring a dedicated guest kernel boundary.

3. **Compiler Facts (`ftlc --facts`)**
   - The `c23` and `gopkg` backends verify optimizer-reported facts (`allocates: null`, `syscall: null`, bounded `NOSPLIT` frames, zero forbidden registers `R14`/`BP`/`SP`, mandatory `VZEROUPPER` on AVX2 `YMM` leaves) prior to embedding or sealing receipts.
   - Any emitted binary claiming zero-allocation or syscall-free execution must satisfy its `.kdreceipt.json` contract.

4. **Supply-Chain Provenance & Self-Hosting Verification**
   - Builds support deterministic **SLSA v1.0 / in-toto provenance** (`*.slsa.json`), **CycloneDX 1.5 SBOMs** (`*.cdx.json`), and byte-for-byte reproducible emission across `c23`, `gopkg`, `wasm32`, and `js`.
   - Artifact auditors verify static ELF (`DT_NEEDED == 0`, non-executable `PT_GNU_STACK`), freestanding WASM (strict import allowlist, section bounds), CSP-safe JS (zero `eval`/`new Function`/`innerHTML`), and `CGO_ENABLED=0` GoPkg output.
   - The self-hosted compiler (`selfhost/compiler.kd`) maintains a **Stage-2 == Stage-3 cryptographic SHA-256 fixed point** across both generated C23 source and static x86-64 ELF binaries, protecting against undetected compiler drift.

5. **Minimal Supply-Chain Surface**
   - Kuda ships with **zero `node_modules`**, **zero CGo required for the compiler CLI and native Vulkan loader**, and **zero imports of the 206-grammar `gotreesitter/grammars` catalog**.
   - Third-party runtime dependencies are restricted to `gotreesitter` (standalone grammar runtime + per-language grammars such as `cobol`, `fortran`, `lean`) and `cells` (sandbox runtime).

## Supported Versions

| Version | Supported |
| --- | --- |
| `0.1.x` / `main` | Yes |
