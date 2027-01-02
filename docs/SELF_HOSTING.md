# How the compiler builds itself

Kuda's compiler is written in Kuda. A working `kuda` executable, called the **seed**, compiles the next one. You can build an application with the installed compiler without rebuilding Kuda.

## Which check should I run?

| When | What to run from the repository root | What it checks |
| --- | --- | --- |
| Trying a compiler edit | [Build one candidate](#try-a-compiler-edit) and run the affected tests | The new code builds and handles those cases |
| Updating `dist/kuda` | [Run the build task](#rebuild-it-with-one-command) | Two successive builds produce identical bytes |
| Preparing a compiler or runtime change for review | [Run the isolated bootstrap](#check-it-in-isolation) | The compiler reproduces itself with both the checkout and its embedded bundle |
| Preparing a release | [Run the packager](#check-the-release-archives) | The isolated check passes, each archive contains the inputs needed to rebuild, binary headers validate, and the packaged Linux test suites pass |

## Try a compiler edit

Build once to a separate path. This example tests a browser compiler change and leaves the installed compiler and `dist/kuda` alone.

```sh
seed="$(command -v kuda)"
mkdir -p dist
"$seed" build --bundle kudac/standalone/native.libs -o dist/kuda-dev kudac/standalone
dist/kuda-dev run scripts/test_kudac_browser.kd -- "$PWD/dist/kuda-dev"
```

Choose a [suite for your change](../CONTRIBUTING.md#which-suite-covers-what). Save the isolated rebuild for the candidate you intend to submit.

## Rebuild it with one command

From the top folder of the repository, with `kuda` on your `PATH`:

```sh
KUDA_BIN="$(command -v kuda)" kuda run build.kd -- build
```

```text
==> dist/.kuda-first-1180443
==> dist/.kuda-second-1180443
Installed byte-identical rebuild in dist/kuda
```

The seed builds a first compiler, and the first compiler builds a second. When the two are the same, byte for byte, the task writes `dist/kuda`.

If the first two builds differ, the task builds a third compiler with the second. It installs the third only if the second and third match. Otherwise it prints `compiler rebuild mismatch` and stops. The task compares bytes, so a change to code generation can trigger the third build even when the version string stays the same.

Use a seed from **v0.21.0 or later**. The current sources exceed the token limit of v0.20.0. For seeds with a smaller bundle limit, `build.kd` can first build a temporary compiler with `kudac/standalone/bootstrap.libs`.

## Rebuild it by hand

Each step is a normal `kuda build`. Here every compiler starts with an empty environment, so it cannot find any other tool:

```sh
libs=kudac/standalone/native.libs
seed="$(command -v kuda)"
mkdir -p dist
env -i "$seed" build --bundle "$libs" -o dist/k1 kudac/standalone
env -i dist/k1 build --bundle "$libs" -o dist/k2 kudac/standalone
env -i dist/k2 build --bundle "$libs" -o dist/k3 kudac/standalone
cmp dist/k2 dist/k3
```

1. The seed builds `k1` from the sources. If the seed is another version, `k1` can differ from `k2`, because another compiler made it.
2. `k1` builds `k2`. Now the compiler and the sources are the same version.
3. `k2` builds `k3`. `cmp` prints nothing, because the two files are equal.

A compiler that builds an exact copy of itself has reached a **fixed point**.

`--bundle` puts the files that `native.libs` lists into the compiler: the library, the grammar and the parts that go into each program. That is why `kuda` works as one file with no folder beside it.

To build the compiler for another system, repeat the last `kuda build` with `--platform=linux/arm64`, `--platform=darwin/arm64` (macOS on Apple silicon) or `--platform=windows/amd64`, and another output name. Use `--all-platforms` with the packager below to archive all four targets with verified headers and `SHA256SUMS`.

## Check it in isolation

```sh
KUDA_BIN="$(command -v kuda)" kuda run build.kd -- bootstrap
```

This task needs Linux, `readelf` and [Bubblewrap](https://github.com/containers/bubblewrap). Each build runs in a fresh sandbox with one compiler, read-only inputs, an empty environment and no network.

### Why four stages?

Each stage builds the same `kudac/standalone` source. The **stage number names the executable produced**. The first three builds take the grammar, checker, runtime and libraries from the files listed in `native.libs`.

| Stage | Built by | Why run it? |
| --- | --- | --- |
| 1 | The trusted seed | Get a compiler built from this checkout. Its bytes may reflect the seed's older code generator. |
| 2 | Stage 1 | Rebuild with the checkout's own code generator. This is the reference executable. |
| 3 | Stage 2 | Repeat with the same inputs. Matching stage 2 establishes a fixed point. |
| 4 | Stage 3 | Omit `--bundle`. The compiler still reads the standalone source but must use its embedded copies of the other inputs. Matching stage 3 checks that the bundle can reproduce the compiler. |

The [verifier](../scripts/selfhost_native.kd) compares stages **2, 3 and 4** byte for byte. A difference between stages 1 and 2 alone is allowed. If 2 and 3 differ, check for unstable code generation or inputs. If only 4 differs, start with the [bundle manifest](../kudac/standalone/native.libs) and the embedded inputs.

As a control, the verifier changes the compiler's version text in an isolated source copy and checks that the rebuilt program reports the changed version.

## Check the release archives

Run the packager from a clean Linux/amd64 checkout. Pick a new output directory. The `--both` option needs `qemu-aarch64` on `PATH`.

```sh
seed="$(command -v kuda)"
mkdir -p dist
"$seed" run scripts/package_selfhost_native.kd -- "$seed" "$PWD/dist/release-check" --both
"$seed" run scripts/package_selfhost_native.kd -- "$seed" "$PWD/dist/release-all" --all-platforms
```

The packager runs the four stages, rebuilds from the packaged files, and runs all **110** release suites (`scripts/run_suites.kd`). With `--both`, it also checks that the Linux/arm64 compiler reproduces both itself and the Linux/amd64 compiler. With `--all-platforms`, it additionally cross-builds and archives `linux/arm64` (ELF64 AArch64 header check, plus emulated round-trip checks when `qemu-aarch64` is on `PATH`), `darwin/arm64` (Mach-O 64-bit ARM64 magic and ad-hoc `LC_CODE_SIGNATURE` check), and `windows/amd64` (PE32+ `bin/kuda.exe` `MZ`/`PE\0\0`/`0x8664` check plus pure-Kuda `kuda-selfhost-windows-amd64.zip`, `#724`), each with its own `.sha256` sidecar and per-archive `SHA256SUMS`. Before running `scripts/package_dist.kd -- --version 0.26.0 --dist <dir> --out <out>`, generate the aggregate `<dir>/SHA256SUMS` (`cd <dir> && sha256sum kuda-selfhost-*.tar.gz kuda-selfhost-*.zip > SHA256SUMS`). Multi-OS CI verifies native self-host fixed-point builds across all four platforms (`5/5` green jobs in `v0.26.0`). Omit both flags to package only Linux/amd64.

Note: `kuda daemon` (`#720`, `#725`) accelerates repeated `check`/`build` runs on Linux, and `--jobs=<N>` / `KDFN1`/`.kfc` accelerate MIR codegen across all four native targets from Linux hosts (`#718`, `#726`). Self-host fixed-point checks remain strictly bit-exact regardless of `--jobs` or `--daemon`.

The compiler manual describes [this check](../kudac/standalone/README.md#verify-the-bootstrap-in-isolation) and [the release archives](../kudac/standalone/README.md#package-a-verified-compiler) in full.

## What a fixed point tells you

It shows that the compiler reproduced its own bytes under the tested conditions. A compiler can reproduce a bug, so run the behavior tests too. A modified seed could also propagate a change through every stage. Check where your seed comes from and verify the release archive against a trusted checksum.

The first seed was built with the Go-based compiler, which is retired. Its source is at the Git tag `bootstrap-go-archive`.

## Where the parts are

| Path | What it holds |
| --- | --- |
| `kudac/standalone/` | The compiler program: commands, machine code, output files |
| `kudac/` | The parser, the checker and other parts that the compiler and its tools share |
| `kudac/standalone/native.libs` | The list of files that go into the compiler |
| `kudac/standalone/bootstrap.libs` | Slim file list for two-stage stage-0 bootstrap from older 8 MiB bundle-capped seeds (current `main` requires `v0.21.0+` due to `v0.20.0`'s 1M-token cap) |
| `scripts/selfhost_native.kd` | The check in isolation |
| `scripts/package_selfhost_native.kd` | The check, then a release archive |
| `scripts/run_suites.kd` | The test suites, several at the same time |

## The first compiler in Kuda

`selfhost/compiler.kd` is an earlier compiler in one file. It handles a part of the language and writes C. The Go-based compiler built it, and it reached a fixed point too. It stays as a record: today's compiler does not build it. [selfhost/RESULTS.md](../selfhost/RESULTS.md) has its measurements, and [Benchmarks](../BENCHMARKS.md) has the checksums of an earlier version of it.
