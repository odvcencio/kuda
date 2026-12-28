# Contributing to Kuda

Thank you for contributing to Kuda (`δ&`). Every change should preserve Kuda's core invariants: zero-GC default execution, strict Plan 9 capability safety, reproducible multi-target lowering, and minimal dependency footprint.

## Developer Setup

### Prerequisites

- **Go** `1.26.11` or newer (for the frozen Stage-0 host bootstrap)
- **Dependencies** (zero `replace` directives in `go.mod`):
  - `github.com/odvcencio/gotreesitter v1.0.0-rc.4`
  - `github.com/odvcencio/cells v0.5.0`
  - `m31labs.dev/mdpp v0.6.3`
- **Optional toolchain binaries** (auto-discovered via env vars, `PATH`, and standard user install paths):
  - `ftlc` (`$FTLC`, `PATH`, `~/.local/bin/ftlc`, or `~/.ftlc/bin/ftlc`) — required for `bin` (`c23`), `gopkg` AVX2 `.s`, `cellrun`, `selfhost`, and `kudac` C23 parity checks
  - `node` (`$KUDA_NODE`, `$NODE`, `PATH`, or latest `~/.nvm/versions/node/*/bin/node`) — required for WASM32/JS runtime parity tests
  - `naga` (`PATH` or `~/.cargo/bin/naga`), `glslangValidator`, `spirv-val`, `libvulkan.so.1` — required for live Vulkan & shader validation tests

Verify your local environment with:

```sh
kuda run build.kd -- doctor
```

## Coding & Repository Rules

0. **No new Go code, no Makefiles, no shell scripts**: Zero new `.go` files, zero net Go line growth (`go_added <= go_deleted`), zero Makefiles, and zero shell scripts. Implement all new features and automation in pure Kuda (`kudac/*.kd`, `stdlib/*.kd`, `x/*.kd`, `build.kd`, `scripts/*.kd`). See [`AGENTS.md`](AGENTS.md) section 0 for the strictly bounded exceptions.
1. **No root `gotreesitter/grammars` catalog imports**: Never import `github.com/odvcencio/gotreesitter/grammars` in production or test code. Import only `grammar.Blob()` (`grammar/kuda.bin`) or standalone single-language grammars (`gotreesitter/grammars/{cobol,fortran,lean}`).
2. **No host-specific paths or machine names**: Never commit absolute home paths (`/home/...`), temporary scratch paths, or local hostnames. Resolve external tools via env vars, `PATH`, or user-home relative fallbacks.
3. **Document every `KDxxxx` diagnostic code**: Every diagnostic code emitted under `frontend/`, `pkg/`, `check/`, `emit/`, `kdm/`, or `lint/` uses the `KDxxxx` prefix and must have a matching catalog entry in `frontend/diag_catalog.go` (enforced by `frontend/diag_catalog_test.go`).
4. **Pure Kuda identifiers**: Use `kd_` / `_kd_` / `__kd_` / `KD_` prefixes for emitted C23/WASM runtime symbols.
5. **No stray artifacts**: Keep compiled binaries, `.ppm`, `.spv`, `.kuda/`, `.slsa.json`, `.cdx.json`, and `node_modules` out of git.

## Required Verification Gates

Run all commands with `GOWORK=off` from the repository root:

```sh
# Enforce the pure-Kuda policy (0 new .go, net <= 0, 0 Makefiles, 0 shell scripts)
kuda run scripts/check_policy.kd -- origin/main

# Static checks (both pure-Go and CGo paths)
kuda run build.kd -- vet

# Full race-detector test suite (all packages)
kuda run build.kd -- test-race

# Self-hosting Stage-1 -> Stage-2 -> Stage-3 fixed-point check
kuda run build.kd -- bootstrap

# Fuzz smoke tests (parser/checker/lowerer, manifest)
kuda run build.kd -- fuzz-smoke
```

## Pull Request Checklist

- [ ] `kuda run scripts/check_policy.kd -- origin/main` passes (0 new `.go`, net Go `<= 0`, 0 Makefiles, 0 shell scripts).
- [ ] `kuda run build.kd -- vet` passes cleanly (`CGO_ENABLED=0` and `CGO_ENABLED=1`).
- [ ] `kuda run build.kd -- test-race` passes across all packages with tests.
- [ ] `kuda run build.kd -- bootstrap` confirms `fixed_point_c: true` and `fixed_point_bin: true` (required for changes touching `frontend/`, `ir/`, `emit/c23/`, `emit/c23parser/`, or `selfhost/`).
- [ ] New or modified `KDxxxx` diagnostic codes are documented in `frontend/diag_catalog.go` with valid `GoodExample` snippets.
- [ ] New tests cover both success and failure/boundary paths, and regression fixes cite failing-before/passing-after results.
- [ ] `git status` is clean with zero host-specific paths, secrets, or stray build outputs.
