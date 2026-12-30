# How the compiler builds itself

Kuda's compiler is written in Kuda. To build it you need one file: an earlier `kuda` program, called the **seed**. No C compiler, assembler or linker takes part. This page shows how to rebuild the compiler and how to check that the result is the same every time.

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

A seed of another version, such as the newest release, writes a first compiler with other bytes. The task then builds a third compiler with the second, prints a third `==>` line, and writes `dist/kuda` only if the second and the third are the same. Otherwise it prints `compiler rebuild mismatch` and stops. If an older seed cannot load `kudac/standalone/native.libs` directly (for example `v0.20.0`'s 8 MiB bundle cap, since `native.libs` has 284 entries and is ~8.13 MiB framed at `c83d12eb`), `build.kd` automatically builds a slim stage-0 compiler from `kudac/standalone/bootstrap.libs` (122 entries, ~4.55 MiB framed) first and uses it to compile the full bundle.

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

To build the compiler for another system, repeat the last `kuda build` with `--platform=linux/arm64`, `--platform=darwin/arm64` (macOS on Apple silicon) or `--platform=windows/amd64`, and another output name. Release archives exist only for Linux.

## Check it in isolation

```sh
KUDA_BIN="$(command -v kuda)" kuda run build.kd -- bootstrap
```

This task needs `readelf` and [Bubblewrap](https://github.com/containers/bubblewrap), a tool that starts a program in a sandbox. Each step sees one compiler, the source files as read-only, an empty environment and no network. It runs four steps. The last uses only the sources inside the third compiler, and compilers two, three and four must be equal. Then it runs tests on the result.

The compiler manual describes [this check](../kudac/standalone/README.md#verify-the-bootstrap-in-isolation) and [the release archives](../kudac/standalone/README.md#package-a-verified-compiler) in full.

## What a fixed point tells you

It shows that this source builds this compiler, and that nothing from your machine gets into it. It does not show that the seed is honest: a changed seed could put the same change into each compiler that it builds. Check where your seed comes from. A release archive has a `.sha256` file beside it.

The first seed was built with the Go-based compiler, which is retired. Its source is at the Git tag `bootstrap-go-archive`.

## Where the parts are

| Path | What it holds |
| --- | --- |
| `kudac/standalone/` | The compiler program: commands, machine code, output files |
| `kudac/` | The parser, the checker and other parts that the compiler and its tools share |
| `kudac/standalone/native.libs` | The list of files that go into the compiler |
| `kudac/standalone/bootstrap.libs` | Slim file list for two-stage stage-0 bootstrap from seeds with an 8 MiB bundle cap (such as `v0.20.0`) |
| `scripts/selfhost_native.kd` | The check in isolation |
| `scripts/package_selfhost_native.kd` | The check, then a release archive |
| `scripts/run_suites.kd` | The test suites, several at the same time |

## The first compiler in Kuda

`selfhost/compiler.kd` is an earlier compiler in one file. It handles a part of the language and writes C. The Go-based compiler built it, and it reached a fixed point too. It stays as a record: today's compiler does not build it. [selfhost/RESULTS.md](../selfhost/RESULTS.md) has its measurements, and [Benchmarks](../BENCHMARKS.md) has the checksums of an earlier version of it.
