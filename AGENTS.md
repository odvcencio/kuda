# AGENTS.md — Working in Kuda (`δ&`)

This guide is for human contributors and coding agents modifying `github.com/odvcencio/kuda`. Keep changes minimal, deterministic, dependency-free, and grounded in measured verification.

## 1. Repository Map

| Path | Role |
|---|---|
| `grammar/` | Canonical `GLR=0` `.kd` grammar (`grammar.go`, embedded `kuda.bin`, `highlights.scm`, `tags.scm`) |
| `ir/` | Frozen Typed MIR (`types.go`, `mir.go`, `receipt.go`, pure optimizer `opt.go`) |
| `frontend/` | Lex/parse, `sema`, generics, `@derive`, `@grad`, `@requires`/`@ensures`, `cap` synthesis, `consteval`, `@fsm` (`KD2701`–`KD2703`), `par` race (`KD3007`), `@budget` (`KD3006`), `diag_catalog.go` (`64/64`), fuzzers |
| `pkg/` | `kuda.toml` manifest, workspaces, `kuda.lock`, import DAG (`KD5001`), `[capabilities]` (`KD4202`), `.kuda/cache/` |
| `stdlib/` | 16 core embedded Kuda modules imported as `std.*` |
| `x/` | 7 embedded application modules imported as `x.*` (`media`, `netplay`, `scene3d`, `slides`, `textlayout`, `turboquant`, `web`) |
| `emit/` | Backends: `c23/` (`ftlc`/`zig`/`clang`/`gcc`), `portable/` (9 zero-C targets), `gopkg/` (`CGO_ENABLED=0` Plan 9 `.s` + `-race` twin), `wasm32/` (`0xFD` `simd128`), `js/` (`cap_bridge`, `nav_loader`, `kdm_hydrate`), `c23parser/` |
| `kdm/` & `devserver/` | Zero-VDOM `.kdm` markup, file-based router, `@action` CSRF, formal verifier (`KD6007`/`KD6008`), live HTTP/SSE server |
| `std/` & `scene3d/` | Go host, GPU, and compiler runtime libraries (`decimal`, `gfx3d`, `netplay`, `sci`, `task`, `turboquant`, `web`) and standalone native/browser `scene3d` (`0` `std/web` imports) |
| `dsl/` & `legacy/` | `dsl/arbiter/` (`.arb`), `dsl/eos/` (`.eos`), `legacy/` (COBOL/Fortran + Lean 4 receipts) |
| `verify/` & `lint/` | Abstract contracts, `rfork` attenuation, deadlock/budget prover, FSM prover, TLA+/Lean 4/Mermaid exports, architectural watch-out linter (`KD7001`–`KD7014`) |
| `attest/` & `cellrun/` | SLSA v1.0, CycloneDX 1.5 SBOM, `AuditBinaryAuto` (ELF64/Mach-O 64/PE32+/WASM32/JS/GoPkg), Tier-1 `cells v0.5.0` runner |
| `check/`, `lsp/`, `mcp/`, `editors/` | Incremental `overlay` Merkle checker, LSP 3.17 (`.kd` + `.kdm`), MCP `2025-03-26` server, VS Code/Neovim/Zed configs |
| `selfhost/` | Self-hosted `compiler.kd` reaching Stage 2 == Stage 3 cryptographic fixed point |
| `cmd/kuda/` & `examples/` | Unified `kuda` CLI and runnable `.kd`/`.kdm`/`.eos` examples |

## 2. Four Architectural Watch-Outs (Mechanically Enforced)

Every change must uphold these four boundary invariants (full rationale and Do/Don't code in [`docs/ARCHITECTURE_INVARIANTS.md`](docs/ARCHITECTURE_INVARIANTS.md), mechanically checked by `kuda lint` and `lint/arch_guard_test.go`):

1. **`KD7001` — Keep `/gpu` as a coarse command/buffer boundary**: Pass bulk buffers and `FrameGraph` command streams across `/gpu`. Never issue per-pixel or per-tensor 9P `p9::read`/`p9::write` calls inside loops.
2. **`KD7002` — Keep `.kdm` DOM patches coarse and batched**: Compute `signal`, `derived`, and state-machine logic purely in WASM locals/globals and emit at most one fused 24-byte `GSXM` diff per handler dispatch across `/dom/<island>/patches`.
3. **`KD7003` — Never wrap pure in-memory data structures or compiler passes as `memfs` files**: Reserve `memfs` strictly for testing, sandboxing, and genuine `rfork` boundary substitution. Keep `ir/`, `frontend/`, `std/sci/`, `std/turboquant/`, and `selfhost/` purely in memory.
4. **`KD7004` — Keep `cap` schemas minimal**: Expose small, stable 7-verb Plan 9 capability interfaces (`open`/`walk`, `read`, `write`, `ctl`, `stat`, `watch`, `clunk`) with shallow paths (`<= 3` segments, `<= 16` entries) instead of proliferating bespoke verbs or deep virtual hierarchies.

## 3. Hard Repository Rules

- **Public docs in repo; internal design specs & plans in Hyphae only**: Keep `docs/SPEC.md` (canonical language specification), `ROADMAP.md` (high-level public milestone roadmap), and user/contributor operational guides in this repository. Keep all internal feature/design specs, ADRs, RFCs, engineering blueprints, and detailed phase plans exclusively in the Hyphae space (`hypha://m31labs/kuda`).
- **Zero `replace` directives in `go.mod`**: Keep dependencies pinned to published module versions (`github.com/odvcencio/gotreesitter v1.0.0-rc.4`, `github.com/odvcencio/cells v0.5.0`).
- **Zero root `gotreesitter/grammars` catalog imports**: Import only `gotreesitter`, `grammargen`, `overlay`, `taproot/walk`, `taproot/diag`, or standalone leaf grammars (`grammars/{cobol,fortran,lean}`).
- **Zero `node_modules` and zero CGo**: Go packages stay `CGO_ENABLED=0`-clean; accelerate Go hot paths via `kuda build --target=gopkg`.
- **Zero host-specific paths or legacy prefixes**: Commit no developer home-directory paths, local machine names, or pre-rename diagnostic/symbol prefixes (always use `KDxxxx` / `kd_`).
- **Canonical `GLR=0` grammar**: Any `grammar/grammar.go` edit must regenerate `grammar/kuda.bin` with zero LR conflicts and keep `emit/c23parser` parity passing.
- **Diagnostic catalog at 100%**: Every `"KD[0-9]{4}"` code emitted across `frontend/`, `pkg/`, `check/`, `emit/`, `kdm/`, and `lint/` must be documented in `frontend/diag_catalog.go` with a valid `GoodExample`.
- **Do not weaken security or verification gates**: Never suppress `KD6xxx` XSS/A11y/formal checks, `KD3006`/`KD3007` budget/race checks, `AuditBinaryAuto` checks, or `kuda web-build --verify`.
- **Versioning policy (`v0.x.0` until production-proven)**: Hold `v1.0.0` until Kuda has real external users, battle-tested production applications, and explicit maintainer sign-off. Continue cutting `v0.x.0` minor releases (`v0.8.0`, `v0.9.0`, `v0.10.0`, ...).

## 4. Verification Commands

Always run with `GOWORK=off`:

```sh
GOWORK=off CGO_ENABLED=0 go vet ./...
GOWORK=off CGO_ENABLED=1 go vet ./...
GOWORK=off go test -race -count=1 ./...
GOWORK=off go run ./cmd/kuda doctor
GOWORK=off go run ./cmd/kuda check stdlib
GOWORK=off go run ./cmd/kuda check x
GOWORK=off go run ./cmd/kuda check examples
GOWORK=off go run ./cmd/kuda bootstrap --json
```

When modifying `lint/`, `kdm/`, `std/gfx3d/`, `std/sci/`, `std/turboquant/`, `frontend/`, or `ir/`, also run `GOWORK=off go test -race -v -count=1 ./lint` (and `kuda lint`) to confirm zero Watch-Out violations.

## 5. Pull Request Expectations

1. State what changed, why, and which invariants/backends are affected.
2. Include exact commands and results (`go vet`, `-race`, relevant fuzzers, or live target proofs).
3. Keep commits cleanly scoped and signed off by the repository author with zero stray binaries, `.kuda/` caches, `.wasm`, `.ppm`, `.spv`, `.slsa.json`, or `.cdx.json` artifacts.
4. Update matching docs under `docs/` (and verify any fenced `kuda`, `lean`, or `kdm` snippets parse with zero errors).
