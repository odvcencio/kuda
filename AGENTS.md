# AGENTS.md — Working in Kuda (`δ&`)

This guide is for human contributors and coding agents modifying `github.com/odvcencio/kuda`. Keep changes minimal, deterministic, dependency-free, and grounded in measured verification.

## 0. Hard Rule: Pure Kuda Only (Zero Go, Zero Makefiles, Zero Shell Scripts)

**All Kuda, everywhere.** As of `v0.16.0`, the repository is 100% pure Kuda powered by the self-hosted native compiler in `kudac/standalone/` (`v0.17.0+`). The retired Stage-0 Go compiler is preserved in git history at immutable tag `bootstrap-go-archive` (`v0.15.1`).

- **Zero `.go` files** anywhere in the repository (`go_added <= 0`, zero new Go files).
- **Zero Makefiles (`Makefile`, `makefile`, `GNUmakefile`) and zero `.sh` scripts** anywhere in the repository. All automation lives in `build.kd` and `scripts/*.kd`.
- **Self-documenting CLI (offline, no external docs checkout needed):**
  - `kuda idioms` (`--json`, optional section filter) / `kuda api idioms` / `kuda api style` — embedded [`docs/IDIOMATIC_KUDA.md`](docs/IDIOMATIC_KUDA.md)
  - `kuda api [topic|std.mod|x.mod|search <q>]` — embedded stdlib and language API reference
  - `kuda explain-error [--all] <KDxxxx>` — diagnostic catalog explanations and remediation
- **Mechanical gate:** run `kuda run scripts/check_policy.kd -- origin/main` before every PR (`kuda run build.kd -- check-policy`).

## 1. Repository Map

| Path | Role |
|---|---|
| `kudac/standalone/` | Self-hosted zero-Go native compiler & CLI (`linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64`), bundling `pkg kudac`, `runtime/`, and `generator/` |
| `kudac/` | Pure-Kuda compiler library: `gtsv3`, `ast`, `sema`, `ir`, `lower`, `emit_*`, `native_*`, `entity`, `pkg`, `lint`, `fmt`, `verify`, `doc`, `test_runner`, `lsp`, `mcp`, `cli_main` |
| `build.kd` & `scripts/` | Pure-KudaScript task runner, policy gate (`check_policy.kd`), 4-stage self-host packager (`package_selfhost_native.kd`), PTX generators, and native verification suites |
| `grammar/` | Canonical `GLR=0` `.kd` grammar (`kuda.rules` and tree-sitter queries). The native compiler builds the parser table from the rules. |
| `stdlib/` | Embedded core Kuda modules imported as `std.*` |
| `x/` | Embedded application modules imported as `x.*` (`font`, `mdpp`, `media`, `netplay`, `scene3d`, `textlayout`, `turboquant`, `web`) |
| `emit/` | Pure-Kuda native Linux runtime helper (`emit/native/linux.kd`) |
| `docs/` | Canonical language & contributor docs (`SPEC.md`, `IDIOMATIC_KUDA.md`, `NATIVE.md`, `PACKAGES_AND_STDLIB.md`, `ARCHITECTURE_INVARIANTS.md`, etc.) |
| `site/` | Pure-Kuda + Shimu site & playground (`kuda.m31labs.dev`) |
| `selfhost/` | Historical Stage-1/Stage-3 archives (`compiler.kd`) plus pure-Kuda `run_bootstrap.kd` wrapper |
| `corpus/`, `bench/`, `examples/` | Multi-language CST corpus, benchmarks, and runnable `.kd`/`.kdm` examples |
| `kdm/`, `mcp/`, `editors/` | Markup assets, MCP metadata, and editor integrations |

## 2. Four Architectural Watch-Outs

Every change must uphold these boundary invariants (see [`docs/ARCHITECTURE_INVARIANTS.md`](docs/ARCHITECTURE_INVARIANTS.md); `kuda lint` checks all but `KD7002`, which no command reports):

1. **`KD7001` — Keep `/gpu` as a coarse command/buffer boundary**: Pass bulk buffers and `FrameGraph` command streams across `/gpu`, never per-pixel or per-tensor 9P calls inside loops.
2. **`KD7002` — Keep `.kdm` DOM patches coarse and batched**: Emit at most one fused 24-byte `GSXM` diff per handler dispatch across `/dom/<island>/patches`.
3. **`KD7003` — Never wrap pure in-memory data structures or compiler passes as `memfs` files**: Reserve `memfs` for testing, sandboxing, and genuine `rfork` boundary substitution.
4. **`KD7004` — Keep `cap` schemas minimal**: Expose small, stable Plan 9 capability interfaces (`<= 3` segments, `<= 16` entries).

## 3. Repository Rules

- **Follow [`docs/IDIOMATIC_KUDA.md`](docs/IDIOMATIC_KUDA.md)** (also via `kuda idioms`): grouped `const (...)` blocks with named ASCII bytes, `guard cond else { ... }` early returns + `defer`, `match` & named error enums, `for..in` & compound ops, clean inference (`...u64` only above `i64::MAX` or ambiguous shifts), least-privilege capabilities (imported-only `KD4202`), zero-alloc/`@realtime`/`arena` discipline, and fail-closed error/overflow handling.
- **Public docs in repo; internal design specs & plans in Hyphae only**: Keep `docs/SPEC.md`, `docs/IDIOMATIC_KUDA.md`, `ROADMAP.md`, and operational guides here; internal specs, ADRs, RFCs, and phase plans live in `hypha://m31labs/kuda`.
- **Zero `node_modules`, zero CGo, zero host-specific paths**: Commit no developer home-directory paths, local machine names, or private registry hostnames.
- **Do not weaken security or verification gates**: Keep `KD4202` allowlists minimal (never widen for unimported dependencies), keep `KD3402`/`KD3405`/`KD8003` `@realtime` checks, and keep `seal`/`cell-run` fail-closed.
- **Versioning policy (`v0.x.y` until production-proven)**: Hold `v1.0.0` until sustained external use and explicit maintainer sign-off.

## 4. Verification Commands

Use an absolute `KUDA_BIN` pointing to a trusted standalone `kuda` binary:

```sh
kuda run scripts/check_policy.kd -- origin/main
kuda fmt --check <modified-file.kd>
kuda check kudac
kuda check kudac/standalone
kuda run build.kd -- build
```

For compiler/runtime changes, run the 3- or 4-stage self-host fixed-point gate (`sha256(stage2) == sha256(stage3) == sha256(stage4)`):

```sh
KUDA_BIN=/abs/path/to/kuda kuda run scripts/package_selfhost_native.kd -- "$KUDA_BIN" /tmp/kuda-out --both
```

Run all suites of a release at the same time with `kuda run scripts/run_suites.kd -- /abs/path/to/kuda`. A new suite needs a line in the list of that script and an entry in the file list of `package_selfhost_native.kd`.

Run targeted native suites as applicable (`scripts/test_kudac_{verdict,cli,tools,errors,codegen,darwin,fmt,seal,cell,namespace,facts,pprof,net_wakeup,tls,uring,realtime,vector,collections,native_io,native_serve,tape,where,capacity}.kd`).

## 5. Pull Request Expectations

Every pull request follows `.github/pull_request_template.md`. `buckley pr` fills its sections from the branch's commits and from the notes you pass with `--context-file`. Sections of the notes headed Testing, Evidence, Not verified and Known gaps are copied word for word. A box of the checklist is ticked only when the notes repeat that line, ticked, under a `Checklist` heading, so tick a box only for a command you ran. A line about files the change does not touch counts as true.

1. State what changed, why, and which invariants/platforms are affected.
2. Include exact commands and results (`check_policy.kd`, `kuda fmt --check`, `kuda check`, fixed-point SHA-256, and targeted suite results).
3. Keep commits cleanly scoped with zero stray binaries, `.kuda/` caches, `.wasm`, `.ppm`, `.spv`, `.slsa.json`, or `.cdx.json` artifacts.
4. Update matching docs under `docs/` when user-visible behavior changes.
