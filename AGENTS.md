# AGENTS.md — Working in Kuda (`δ&`)

This guide is for human contributors and coding agents modifying `github.com/odvcencio/kuda`. Keep changes minimal, deterministic, dependency-free, and grounded in measured verification.

## 0. Hard Rule: No New Go Code, No Makefiles, No Shell Scripts

**All Kuda, everywhere.** Do not add new Go code, Makefiles, or shell scripts to `odvcencio/kuda`. The Stage-0 Go compiler is frozen in maintenance and retirement mode while pure-Kuda `kudac/` absorbs every compiler and CLI capability.

- **Zero new `.go` files** anywhere in the repository: no new Go packages, CLI subcommands, MCP tools, or `*_test.go` files.
- **Zero net Go line growth**: `go_added <= go_deleted` across every PR.
- **Zero Makefiles (`Makefile`, `makefile`, `GNUmakefile`) and zero shell scripts** anywhere in the repository. Every task runner, policy check, bootstrap driver, release packager, and verification script is written in KudaScript (`.kd`).
- **All new features MUST be written in pure Kuda**:
  - Compiler, CLI, formatter, doc, test, merge, and analysis tooling → `kudac/*.kd`
  - Core standard library → `stdlib/*.kd`
  - Application modules → `x/*.kd`
  - Task runners, scripts, and verification harnesses → `build.kd`, `scripts/*.kd`, `selfhost/*.kd`, `bench/**/*.kd`
- **Strictly bounded edits to existing `.go` files** (only these four exceptions are allowed):
  1. Deleting Go code as `kudac` absorbs subsystems.
  2. Zero-net-line release version metadata (`kudaVersion`, `CompilerVersion`, existing version assertions).
  3. Adding a new `.kd` unit name to the existing unit slice in `kudac/driver.go` (0 net Go lines) so `kudac` bundles a new `kudac/*.kd` file.
  4. Security or bootstrap-blocking Stage-0 bugfixes explicitly approved by the repository owner.
- **Mechanical gate**: run `kuda run scripts/check_policy.kd -- origin/main` before every PR (`kuda run build.kd -- check-policy`).

## 1. Repository Map

| Path | Role |
|---|---|
| `kudac/` | **Primary target for new features**: pure-Kuda self-hosted compiler & native CLI (`gtsv3`, `ast`, `sema`, `ir`, `lower`, `emit_*`, `native_*`, `entity`, `pkg`, `lint`, `fmt`, `verify`, `doc`, `test_runner`, `lsp`, `mcp`, `cli_main`) |
| `build.kd` & `scripts/` | Pure-KudaScript task runner, policy gate (`check_policy.kd`), zero-Go bootstrap/DDC, release packagers, PTX generators, and native verification scripts |
| `grammar/` | Canonical `GLR=0` `.kd` grammar (`grammar.go`, embedded `kuda.bin`, `highlights.scm`, `tags.scm`) |
| `ir/` | Frozen Stage-0 Typed MIR (`types.go`, `mir.go`, `receipt.go`, pure optimizer `opt.go`) |
| `frontend/` | Stage-0 lex/parse, `sema`, generics, `@derive`, `@grad`, `@requires`/`@ensures`, `cap` synthesis, `consteval`, `@fsm` (`KD2701`–`KD2703`), `par` race (`KD3007`), `@budget` (`KD3006`), `diag_catalog.go`, fuzzers |
| `pkg/` | Stage-0 `kuda.toml` manifest, workspaces, `kuda.lock`, import DAG (`KD5001`), `[capabilities]` (`KD4202`), `.kuda/cache/` |
| `stdlib/` | 16 core embedded Kuda modules imported as `std.*` |
| `x/` | 7 embedded application modules imported as `x.*` (`media`, `netplay`, `scene3d`, `slides`, `textlayout`, `turboquant`, `web`) |
| `emit/` | Stage-0 backends: `c23/` (`ftlc`/`zig`/`clang`/`gcc`), `native/`, `portable/`, `gopkg/`, `wasm32/` (`0xFD` `simd128`), `js/`, `ptx/`, `abi/`, `c23parser/` |
| `kdm/` | Zero-VDOM `.kdm` markup, `@stream component` SSR lowering, formal verifier (`KD6007`/`KD6008`) |
| `verify/` & `lint/` | Abstract contracts, `rfork` attenuation, deadlock/budget prover, FSM prover, loop-fusion verifier, TLA+/Lean 4/Mermaid exports, architectural watch-out linter (`KD7001`–`KD7014`) |
| `attest/` & `cellrun/` | SLSA v1.0, CycloneDX 1.5 SBOM, `AuditBinaryAuto` (ELF64/Mach-O 64/PE32+/WASM32/JS/GoPkg), Tier-1 `cells v0.5.0` runner |
| `internal/` | Internal runtime/docs helpers: `apidoc/`, `embedded/`, `mathcall/`, `mdppdoc/`, `measure/`, `taskwire/` |
| `check/`, `lsp/`, `mcp/`, `editors/`, `k8s/`, `slides/` | Incremental `overlay` Merkle checker, LSP 3.17 (`.kd` + `.kdm`), MCP `2025-03-26` server, VS Code/Neovim/Zed configs, Kubernetes manifest emitter, slides helper |
| `selfhost/` & `bootstrap/` | Self-hosted `compiler.kd` reaching Stage 2 == Stage 3 cryptographic fixed point and zero-Go DDC helpers |
| `cmd/kuda/` & `examples/` | Stage-0 unified `kuda` CLI and runnable `.kd`/`.kdm` examples |

## 2. Four Architectural Watch-Outs (Mechanically Enforced)

Every change must uphold these four boundary invariants (full rationale and Do/Don't code in [`docs/ARCHITECTURE_INVARIANTS.md`](docs/ARCHITECTURE_INVARIANTS.md), mechanically checked by `kuda lint` and `lint/arch_guard_test.go`):

1. **`KD7001` — Keep `/gpu` as a coarse command/buffer boundary**: Pass bulk buffers and `FrameGraph` command streams across `/gpu`. Never issue per-pixel or per-tensor 9P `p9::read`/`p9::write` calls inside loops.
2. **`KD7002` — Keep `.kdm` DOM patches coarse and batched**: Compute `signal`, `derived`, and state-machine logic purely in WASM locals/globals and emit at most one fused 24-byte `GSXM` diff per handler dispatch across `/dom/<island>/patches`.
3. **`KD7003` — Never wrap pure in-memory data structures or compiler passes as `memfs` files**: Reserve `memfs` strictly for testing, sandboxing, and genuine `rfork` boundary substitution. Keep `ir/`, `frontend/`, `kudac/` pure passes, `stdlib/`, `x/`, and `selfhost/` purely in memory.
4. **`KD7004` — Keep `cap` schemas minimal**: Expose small, stable 7-verb Plan 9 capability interfaces (`open`/`walk`, `read`, `write`, `ctl`, `stat`, `watch`, `clunk`) with shallow paths (`<= 3` segments, `<= 16` entries) instead of proliferating bespoke verbs or deep virtual hierarchies.

## 3. Hard Repository Rules

- **Public docs in repo; internal design specs & plans in Hyphae only**: Keep `docs/SPEC.md` (canonical language specification), `ROADMAP.md` (high-level public milestone roadmap), and user/contributor operational guides in this repository. Keep all internal feature/design specs, ADRs, RFCs, engineering blueprints, and detailed phase plans exclusively in the Hyphae space (`hypha://m31labs/kuda`).
- **Zero `replace` directives in `go.mod`**: Keep dependencies pinned to published module versions (`github.com/odvcencio/gotreesitter v1.0.0-rc.4`, `github.com/odvcencio/cells v0.5.0`, `m31labs.dev/mdpp v0.6.3`).
- **Zero root `gotreesitter/grammars` catalog imports**: Import only `gotreesitter`, `grammargen`, `overlay`, `taproot/walk`, `taproot/diag`, or standalone leaf grammars (`grammars/{cobol,fortran,lean}`).
- **Zero `node_modules` and zero CGo**: Go packages stay `CGO_ENABLED=0`-clean; accelerate Go hot paths via `kuda build --target=gopkg`.
- **Zero host-specific paths or legacy prefixes**: Commit no developer home-directory paths, local machine names, or pre-rename diagnostic/symbol prefixes (always use `KDxxxx` / `kd_`).
- **Canonical `GLR=0` grammar**: Any `grammar/grammar.go` edit must regenerate `grammar/kuda.bin` with zero LR conflicts and keep `emit/c23parser` parity passing.
- **Diagnostic catalog at 100%**: Every `"KD[0-9]{4}"` code emitted across `frontend/`, `pkg/`, `check/`, `emit/`, `kdm/`, and `lint/` must be documented in `frontend/diag_catalog.go` with a valid `GoodExample`.
- **Do not weaken security or verification gates**: Never suppress `KD6xxx` XSS/A11y/formal checks, `KD3006`/`KD3007` budget/race checks, `AuditBinaryAuto` checks, or `kuda web-build --verify`.
- **Versioning policy (`v0.x.0` until production-proven)**: Hold `v1.0.0` until Kuda has real external users, battle-tested production applications, and explicit maintainer sign-off. Continue cutting `v0.x.0` minor releases (`v0.11.0`, `v0.12.0`, `v0.13.0`, ...).

## 4. Verification Commands

Always run with `GOWORK=off`:

```sh
kuda run scripts/check_policy.kd -- origin/main
kuda run build.kd -- vet
kuda run build.kd -- test-race
GOWORK=off go run ./cmd/kuda doctor
GOWORK=off go run ./cmd/kuda check stdlib
GOWORK=off go run ./cmd/kuda check x
GOWORK=off go run ./cmd/kuda check examples
GOWORK=off go run ./cmd/kuda bootstrap --json
```

When modifying `lint/`, `kdm/`, `kudac/`, `frontend/`, or `ir/`, also run `GOWORK=off go test -race -v -count=1 ./lint` (and `kuda lint`) to confirm zero Watch-Out violations.

## 5. Pull Request Expectations

1. State what changed, why, and which invariants/backends are affected.
2. Include exact commands and results (`check_policy.kd`, `go vet`, `-race`, relevant fuzzers, or live target proofs).
3. Keep commits cleanly scoped and signed off by the repository author with zero stray binaries, `.kuda/` caches, `.wasm`, `.ppm`, `.spv`, `.slsa.json`, or `.cdx.json` artifacts.
4. Update matching docs under `docs/` (and verify any fenced `kuda`, `lean`, or `kdm` snippets parse with zero errors).
