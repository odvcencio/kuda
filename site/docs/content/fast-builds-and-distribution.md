# Fast builds, benchmarks, and distribution

[[toc]]

Kuda `v0.26.0` is built to keep the edit-check-build loop in single-digit milliseconds, measure real workloads with one reproducible command, and ship self-contained native binaries across Linux, macOS, and Windows with zero external build tools.

## Part 1: compile speed and caching

Four complementary optimizations landed in `v0.25.0`–`v0.26.0`:

### 1. Lazy on-demand bundled stdlib checking (`#719`)

Instead of eagerly type-checking every function in imported `std.*`/`x.*` libraries, the standalone compiler (`kudac/standalone/check.kd`, `packages.kd`) uses token-based transitive reachability and source slicing to check only reachable bundled library functions. Your root package is always eagerly checked, and emitted binaries stay bit-exact:

| Workload | Check speedup | Total build speedup |
| --- | ---: | ---: |
| `std.selena` | **5.6×** | **4.3×** |
| `std.render` | **5.4×** | **4.1×** |
| `std.http` | **3.0×** | **1.6×** |

### 2. 4-target bit-exact `KDFN1`/`.kfc` cache and `--jobs=<N>` (`#669`, `#675`, `#718`, `#726`)

Compiled MIR functions are cached in a single content-addressed index file (`$KUDA_CACHE/fn-v1/<project-hash>.kfc`, format `kuda-fn-cache-v4`). Each entry hashes the compiler SHA-256, target flags, whole-program layout, function signature/body, and transitive inlineable callees.

Cache misses compile in parallel across forked workers via `--jobs=<N>`, `-j <N>`, or `KUDA_JOBS=<N>` (`1..16`, auto-defaulting to `min(ncpu, 4)` when `nfunc >= 64` on eligible Linux `amd64` builds). All four native targets share bit-exact parity (`--jobs=1` == `--jobs=4` == `--jobs=8`):

- `linux/amd64` (`1.11×` parallel speedup on measured large builds)
- `linux/arm64` (`1.23×`, full ARM64/ADRP relocation scanning)
- `darwin/arm64` (`1.08×`, Darwin `libSystem` import-table hashing)
- `windows/amd64` (`#726`: `FnFlagWindows`, `FnValWinRip`, RIP-relative `.idata` descriptors)

### 3. Windows `amd64` MIR codegen (`#726`)

In `v0.26.0`, `windows/amd64` compiles through the optimizing MIR pipeline (**97.6%**, `5,908 / 6,050` functions of `kudac/standalone`, Wine-verified) with `r15`/`r14` reserved, no AMD64 red zone on Windows, Windows `readlink` (`sys_89` reparse-point support, `#714`), and a raised 32 MiB `PEImports` budget (`#716`) with fail-closed `finishPE()` overlap guards.

### 4. Warm CoW fork server (`kuda daemon`, `#720`, `#725`)

On Linux `amd64`/`arm64`, `kuda daemon` keeps a pre-warmed compiler process (with `unpackRuntime()` and its own binary SHA-256 already computed before `accept()`) listening on a `0600` Unix domain socket inside a `0700` directory. It refuses symlinks, verifies `SO_PEERCRED` peer UID equality, and checks the compiler inode tuple with a SHA-256 fallback if the tuple differs.

```sh
kuda daemon start
kuda daemon status
kuda build --daemon -o app main.kd
KUDA_DAEMON=1 kuda check .
kuda daemon stop
```

Measured warm cached build latency drops **2.4×–2.7×** compared to cold CLI invocations:

| Program | Cold cached build | Warm `kuda daemon` |
| --- | ---: | ---: |
| `examples/hello_cell.kd` | `8.68 ms` | **`3.26 ms`** |
| `examples/lrat` | `10.04 ms` | **`3.95 ms`** |
| `std.http` sample | `12.11 ms` | **`4.97 ms`** |

Client arguments and environment variables are hashed identically to cold CLI builds (`#725`), so daemon outputs stay bit-exact with `--no-cache`.

## Part 2: flagship benchmarks (`bench/flagship`)

Run all six live repository workloads with one pure-Kuda command (pass an absolute compiler path):

```sh
kuda run bench/flagship -- /abs/path/to/kuda
kuda run bench/flagship -- /abs/path/to/kuda --json
```

Reference `v0.26.0` numbers on `linux/amd64` (`kuda` binary `18,020,850` bytes, `Linux 6.18.58.1-microsoft-standard-WSL2 x86_64`, `Intel(R) Core(TM) Ultra 9 285`):

| # | Workload | Measurement | Artifact / verification |
| --- | --- | --- | --- |
| 1 | Tiny static exe & launch | `159.86 us` median (`143.72–333.34 us`, w=3, n=25) | **`730 B` ELF**, `8.81 ms` build median |
| 2 | Self-hosted compiler (`kudac/standalone`) | `2250.6 ms` compile | `18,020,850 B` binary (`version` OK) |
| 3 | Sealed streaming LRAT (`examples/lrat --stats`) | **`218.65 MB/s`** (`4,571,048 B` in `20.9 ms`), peak RSS **`4,728 KiB`**, live **`65,540 / 262,144`** clauses | **`17,104 B` ELF**, facts `28,109 B`, seal `1,789 B`, receipt OK |
| 4a | Verified bounds (`examples/sci_interval_ad`) | `verify` `PROVED` (1 inv) | auto `13,972 B` / scalar `13,908 B` (parity), `kernel.wasm` `12,393 B` (`0` imports) |
| 4b | Verified bounds (`examples/verified_simd`) | `verify` `PROVED` (2 inv) | auto `2,862 B` / scalar `2,929 B`, `simd.wasm` `2,824 B` (`0` imports) |
| 5a | `std.aead` ChaCha20-Poly1305 (16 KiB, n=512) | Seal `274.48 MB/s` / Open `282.93 MB/s` | Reverse-order tag verification OK |
| 5b | `std.x25519` (n=128 distinct scalars) | `1,677.0 ops/s` (`76.33 ms`) | Alice/Bob agreement OK |
| 5c | `std.mldsa` ML-DSA-65 (n=16) | Sign `779.00 ops/s` / Verify `4,970.21 ops/s` | Derived Sign+Verify `673.45 ops/s` |
| 6 | Selena shader (`examples/selena/transport/path.sel`) | `5.9 ms` compile median | WGSL `32,095 B`, Metal `34,497 B`, plan `33,617 B` |

The five live 1440p WebGPU browser benchmarks (`Dock 07`, `High Pass`, `Whitecaps`, `Cut Glass`, and `Tidal Lock`) are served locally via `bench/scene3d/live/preview`; on `origin/main` post-`v0.26.0` (`fb025dea` / `#733` and `1abb4dc8` / `#734`), all five support downloadable WebGPU pass `pprof` profiles inspected with `kuda pprof top --focus NAME`.

## Part 3: Day-1 distribution and packaging (`#709`, `#724`)

Release `v0.26.0` (`d92f08a8`) passed **110 / 110** release suites and **5 / 5** green live multi-OS CI jobs (`linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64`, and `darwin_tasks & win-bootstrap`).

### Release artifacts (`scripts/package_selfhost_native.kd` and `scripts/package_dist.kd`)

```sh
# Cross-build all 4 native platforms + Windows PKZIP archive + SHA256SUMS
kuda run scripts/package_selfhost_native.kd -- "$KUDA_BIN" /tmp/kuda-out --all-platforms

# Render deterministic Debian .deb, Homebrew, and WinGet 1.6 manifests
kuda run scripts/package_dist.kd -- --version 0.26.1 --dist /tmp/kuda-out --out /tmp/kuda-pkg
```

| Format | Artifact / manifest | Notes |
| --- | --- | --- |
| Linux tarballs | `kuda-selfhost-linux-{amd64,arm64}.tar.gz` | Static ELF compiler, zero libc dependency |
| macOS tarball | `kuda-selfhost-darwin-arm64.tar.gz` | Apple Silicon native compiler |
| Windows archive | `kuda-selfhost-windows-amd64.zip` (+ `.tar.gz`) | Pure-Kuda PKZIP writer (CRC & byte-for-byte verified) |
| Debian / Ubuntu | `kuda_0.26.1_{amd64,arm64}.deb` | Deterministic pure-Kuda `ar` + POSIX `ustar` + RFC 1952 gzip |
| Homebrew | `packaging/homebrew/kuda.rb` | Formula template for macOS ARM64 & Linux `amd64`/`arm64` |
| WinGet 1.6 | `packaging/winget/M31Labs.Kuda*.yaml` | `InstallerType: zip`, `NestedInstallerType: portable` |
| Container | `packaging/docker/Dockerfile.scratch` | Minimal `FROM scratch` image (`/usr/bin/kuda`, UID `65534:65534`) |
| Editors | `editors/vscode`, `editors/zed` | Synced to `0.26.0` |

When running `kuda run` inside the `FROM scratch` container (which has no shell, libc, or `/tmp`), mount an executable tmpfs:

```sh
docker run --rm --tmpfs /tmp:rw,exec,nosuid,nodev,mode=1777 \
  -v "$PWD/examples:/src:ro" kuda:0.26.0 run /src/hello_cell.kd
```

### Honest distribution status

The repository contains and tests all package generators, manifests, and container builds in CI (`--verify` with `dpkg-deb` and `FROM scratch` Docker build checks). **External Homebrew tap publication, WinGet community repository PR submission, and commercial OS code signing** (Apple Developer ID notarization / Windows Authenticode) are still pending external submission and signing steps.

See [Go interop & self-hosting](/docs/go-interop-and-selfhosting) for the 4-stage fixed-point gate (`sha256(stage2) == sha256(stage3) == sha256(stage4)`).
