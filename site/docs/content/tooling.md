# Commands and editors

[[toc]]

Everything in Kuda is one program with many commands. These five carry a normal day:

```sh
kuda run .
kuda check .
kuda test .
kuda fmt main.kd
kuda build -o app .
```

The dot is the package in the folder where you are. You can also name one file. `kuda test`, `kuda verify` and `kuda explain` then read the other files of its package too, and report on the file that you named. The other commands read that file alone. Arguments for your own program follow `--`, as in `kuda run . -- --port 8080`.

## All commands

`kuda help` prints this list, and `kuda help build` prints the options of one command.

| Build and run | |
| --- | --- |
| `kuda build` | Write a program, module or shader (`--jobs=<N>`, `--daemon`, `--seal`, `--facts`, `--proof`): [Compilation targets](/docs/targets) |
| `kuda run` | Compile a program and start it |
| `kuda daemon` | Manage the warm Linux CoW fork server (`start`, `stop`, `status`; **2.4×–2.7×** faster warm cached builds, `#720`, `#725`) |
| `kuda cell-run` | Start a sealed program in a sandbox |
| `kuda web-build` | Write a WebAssembly module with a page around it |
| `kuda selena` | Turn a Selena shader into WGSL or Metal, or check a graph of passes |
| `kuda targets` | List the targets and platforms |

| Check and test | |
| --- | --- |
| `kuda check` | Report errors, and write no program (lazy on-demand bundled stdlib checking, `#719`) |
| `kuda lint` | Report code that is allowed but doubtful (`--strict` adds `KD7015`–`KD7021`) |
| `kuda test` | Run `test` blocks across a file, package, or recursively with `./...` (`--cell`, `--embed`, `--changed`): [Testing and profiling](/docs/testing) |
| `kuda verify` | Look for input that breaks a rule (`--strict` fails closed on `UNPROVEN`, `#712`): [Verification](/docs/verification) |
| `kuda verify-receipt` | Verify a binary's `.kuda.seal` receipt, ML-DSA-65 signature, `--require-facts`, and `--require-proof` digests |
| `kuda sim` | Run deterministic multi-seed `--tape` simulations |
| `kuda facts` | Print what each function costs (including `vectors` and `mir_fallback`) |
| `kuda pprof` | Inspect CPU profiles (and post-release `std.gpu.pprof` WebGPU pass profiles with `--focus NAME`, `#733`) |
| `kuda tape` | List a recorded run, or compare two |

| Read and learn | |
| --- | --- |
| `kuda explain-error` | Say what an error code means: [Diagnostics](/docs/diagnostics) |
| `kuda explain` | Show the permissions, the layouts and the costs of a file or a package |
| `kuda api` | Search the reference (`kuda api idioms`, `kuda api style`, `kuda api std.sci`) |
| `kuda idioms` | Print the [idiomatic Kuda guide](/docs/idioms) (`--json [section]`) |
| `kuda style` | Print the project-level [style guide](/docs/style) (`--json [section]`) |
| `kuda doc` | Print the documentation of a file: [Markdown and documentation](/docs/markdown-and-docs) |
| `kuda md` | Turn Markdown into HTML |
| `kuda highlight` | Print code as HTML with colors |

| Projects and files | |
| --- | --- |
| `kuda new`, `kuda init` | Make a project in a new folder, or in this one |
| `kuda get` | Fetch the modules of a project |
| `kuda pkg` | Check a manifest and its modules |
| `kuda lock` | Write the lock file, or compare it with the sources |
| `kuda audit` | Check the lock file, the permissions and the versions of the modules |
| `kuda doctor` | Show the version, the module cache and what this machine has |
| `kuda fmt` | Print a file in the standard format |
| `kuda fix` | Propose missing `uses` entries for `main` and conservative `KD7015`/`KD7019` rewrites (`--write` applies safely) |
| `kuda entity`, `kuda merge`, `kuda merge-driver` | Compare and merge files by declaration |
| `kuda font` | Inspect, check, draw, build or shrink a font |
| `kuda grammar` | Make a parser table from grammar rules |
| `kuda mll-dir` | List the sections of an MLL file |
| `kuda lsp`, `kuda mcp` | Serve an editor or an agent |
| `kuda help`, `kuda version` | Print the help, or the version |

Commands that report something take `--json`, for example `kuda check --json .`, so that a script can read the result.

:::note
Use `kuda help` to see all active commands of the self-hosted compiler. Build caches normalize line endings while preserving line numbers so diagnostics and cached builds stay accurate across edits.
:::

## Scripts

A Kuda file can be a script. Put this line at its top, and leave out `pkg` if you like:

```text
#!/usr/bin/env -S kuda run
```

After `chmod +x report.kd` you start it as `./report.kd`. [Getting started](/docs/getting-started) has scripts that read arguments, read the standard input and start other programs.

## Format

`kuda fmt main.kd` prints the file in the standard format and does not change it. To change the file, write the result next to it first:

```sh
kuda fmt main.kd > main.new && mv main.new main.kd
```

`kuda fmt --check main.kd` prints nothing if the file is in the standard format. If it is not, it fails and names the file and the first line that differs, as `main.kd:12: the format differs from the output of kuda fmt, first on this line`. It takes one file at a time.

## Lint

`kuda lint` finds code that builds but looks like a mistake. This is `report.kd`:

```kuda
pkg main

@deprecated("use fresh")
func old() -> i32 {
    return 1
}

func main() -> i32 {
    let unused = 3
    let n = old()
    if false {
        return n
    }
    return 0
}
```

```sh
kuda lint report.kd
```

```text
report.kd:9:5: KD7010 at byte 96: unused local variable
report.kd:11:8: KD7011 at byte 136: branch or loop never runs
report.kd:10:13: KD7018 at byte 123: old is deprecated: use fresh
```

| Code | What it finds | With `--strict` only |
| --- | --- | --- |
| `KD7001` | A call on `/gpu` files inside a loop. Collect the work and send it once. | |
| `KD7003` | `memfs` in a function that should only compute | |
| `KD7004` | A `cap` block that is too large, too deep or has more than one `ctl` file | |
| `KD7010` | A local variable that nothing uses. Start its name with `_` if you want to keep it. | |
| `KD7011` | A branch or a loop that can never run | |
| `KD7015` | `x = x + y`, where `x += y` is shorter | Yes |
| `KD7016` | `module` in place of `pkg` in the first line | Yes |
| `KD7017` | `"{name}"` outside a print call, where it stays as it is | Yes |
| `KD7018` | A call of a function marked `@deprecated("use fresh")` (skipped in same-package `test` blocks) | |
| `KD7019` | Redundant zero initializer on a typed scalar (`var x: T = 0`, `= 0.0`, or `= false`); write `var x: T` | Yes |
| `KD7020` | `func main()` assertion dispatcher inside `*_test.kd`; use named `test "..."` blocks | Yes |
| `KD7021` | `verify` block inside `*_test.kd` (skipped by directory `kuda verify`); move beside code or into `*_verify.kd` | Yes |

`kuda lint` ends with status 1 when it finds something. With `KD7018` alone, it does so only under `--strict`.

Run `kuda test ./...` to discover and run tests recursively across packages while respecting nested `kuda.toml` module boundaries (reported explicitly as `SKIP`, with workspace members deduplicated). Add `--require-tests` in CI to fail if the aggregate runnable test count is zero, `--cell` on Linux to run each test inside a fresh isolated cell, or repeatable `--embed name=path` to supply `@embed_bytes`/`@embed_str` assets directly.

Use `scripts/package_selfhost_native.kd --all-platforms` on Linux to cross-build and archive `linux/amd64`, `linux/arm64`, `darwin/arm64`, and `windows/amd64` (including `kuda-selfhost-windows-amd64.zip`, `#724`) with verified binary headers and `SHA256SUMS`, and `scripts/package_dist.kd` for deterministic `.deb`, Homebrew, and WinGet 1.6 manifests ([Fast builds & distribution](/docs/fast-builds-and-distribution)).

`kuda lint` looks at your own functions. Calls of deprecated functions in `std` and in other modules are reported by `kuda check .`, also as `KD7018`.

## Modules

Name a module and a version in `kuda.toml`, and run `kuda get`:

```toml
[dependencies]
deltadb = "github.com/odvcencio/deltadb@v0.5.0"
```

The version is a Git tag. Import a package of the module by its short name, for example `import deltadb.client`.

### Work on two projects at once

To use a copy on your own disk, set a replacement. The first that exists wins:

1. The variable `KUDA_REPLACE`, for one command: `KUDA_REPLACE=deltadb=../deltadb kuda run .`
2. A line `deltadb = "../deltadb"` under `[replace]` in `kuda.toml`.
3. A dependency that is a folder: `deltadb = { path = "../deltadb" }`.
4. The version in the cache.

A folder in `kuda.toml` starts at the folder of that file. The copy needs a `kuda.toml` with the name of the module, such as `module = "github.com/odvcencio/deltadb"`. Without it, the build stops with `KD5014`.

### Where modules come from

| Module | Command |
| --- | --- |
| A public module on GitHub | `kuda get`. It uses `git` if that is installed. Without `git` it uses its own HTTPS client, on Linux only. `--https` chooses that client. |
| A private module | `kuda get --private <module>@<version>`, which uses your `git` and its keys |
| A module on another server | `kuda get --repo <url> <module>@<version>`, which uses `git` |
| A file on your disk | `kuda get <module>@<version> --archive module.tar.gz`, without a network |

Modules are stored in `$XDG_CACHE_HOME/kuda/mod` or `$HOME/.cache/kuda/mod`. Set `KUDA_MOD_CACHE` to choose another folder. Private modules have a folder of their own in the cache, `private`.

`check`, `build` and `run` only read the cache. If a version is missing, they stop with `KD5014`.

:::warning
`kuda get` has no digest to compare a new module with, so the connection is what protects you from a changed one. Nobody outside this project has reviewed the TLS client in `kuda`, so install `git`: the command then uses the TLS client of your system.
:::

### The lock file

If a project has a `kuda.lock`, every build compares the `.kd` and `.kdm` files of the modules with the digests in it and stops with `KD5010` when one differs. A lock of version 2 also stops a module that asks for more permissions than before (`KD4305`), or for unsafe ones that nobody approved (`KD4306`). With `caps` in `kuda.toml` you set the limit yourself, also without a lock: `lib = { path = "../lib", caps = ["/io/stdout:wo"] }` stops a build with `KD4305` when `lib` asks for more. `kuda lock` writes the file, in version 1, and `kuda lock --verify` compares it with the sources. `kuda audit` also reports a version that is neither a version tag nor a commit (`KD5015`).

## Compare and merge by declaration

Git compares lines. `kuda entity diff` compares functions and types, so moving a function or changing its format is not a change:

```sh
kuda entity diff old.kd new.kd
```

```text
body_changed main::fn::length
```

`kuda merge` joins two versions of a file in the same way. Two people can change two functions next to each other without a conflict:

```sh
kuda merge --base base.kd ours.kd theirs.kd
```

It prints the result, or writes it with `-o`. The order of the declarations, groups such as `const (...)`, comments and empty lines stay as they are. When both sides changed the same part of a declaration, it marks the place as Git does, names the declaration and ends with status 1. Status 2 is an error, and then no result is written.

A change that gives a function more permissions is also a conflict, so that a person looks at it. The message says what the function gains:

```text
kuda: main::fn::load gains /fs:rw in theirs
```

`--allow-cap-widening` turns that off. `--check` checks the merged text together with the other files of its package before it is written.

To let Git use it for all `.kd` files:

```sh
git config merge.kuda.driver 'kuda merge-driver %O %A %B %P'
echo '*.kd merge=kuda' >> .gitattributes
```

## Editors

`kuda lsp` is a language server. It shows errors and four of the lint findings (`KD7001`, `KD7003`, `KD7004` and `KD7011`) while you type, the type or the signature of the name under the cursor, the outline of a file, and the standard format. It completes names, goes to a definition, finds workspace references, and performs cross-package symbol renames. Above each function it shows what the function costs, here for a `main` that prints one line:

```text
code 82 B · frame 48 B · 1 call · no allocation · write
```

Settings for four editors are in the folder [`editors`](https://github.com/odvcencio/kuda/tree/main/editors) of the repository:

| Editor | File |
| --- | --- |
| VS Code | `editors/vscode`: copy the folder into your extensions folder |
| Neovim | `editors/neovim/kuda.lua` |
| Zed | `editors/zed` |
| Helix | `editors/helix/languages.toml` |

For another editor, start `kuda lsp` without options and speak to it over its standard input and output. For errors, it looks at the other files of the package on the disk, so save a file to make its new names known.

For exported (capitalized) package-level symbols inside a `kuda.toml` module workspace, `references` and `rename` scan sibling packages (including qualified, aliased, and selective imports plus `*_test.kd` files), failing closed if a sibling file is unreadable or a symlink; `rename` additionally checks import collisions/shadowing and fails closed if a `.kdm` document mentions the symbol.

## Agents

`kuda mcp` serves a coding agent with the Model Context Protocol. It also takes no options, uses no network and opens no files. An agent sends the text of a file and gets the result as data:

| Tool | Result |
| --- | --- |
| `kuda_check`, `kuda_lint`, `kuda_verify` | Findings with codes and places (`kuda_verify` includes `contracts`: `div_non_zero`, `slice_bounds`, `#712`). `kuda_lint` has the same four rules as the editor |
| `kuda_fmt` | The text in the standard format |
| `kuda_symbols` | The declarations |
| `kuda_api` | A page of the reference |
| `kuda_font_lint`, `kuda_font_specimen` | The check or a picture of a font |

One call takes up to 262,144 bytes of source. The tools see only the text that they get, so let the agent run `kuda check .` for the whole package.
