# Tools around the compiler

This page is for people who set up an editor, an agent, a merge driver or a CI job for a Kuda project. Every tool here is part of the one `kuda` program. `kuda help` lists all commands, and `kuda help <command>` prints the usage of one.

## Check a project in CI

Run this in the folder of a project. Each command ends with a status other than 0 when it finds a problem, so the script stops there.

```sh
set -e
for f in *.kd; do
    kuda fmt --check "$f"
done
kuda lint .
kuda check .
kuda test .
kuda verify .
kuda build --facts -o app .
```

| Command | It answers |
| --- | --- |
| `kuda fmt --check` | Is the file in the standard format? |
| `kuda lint --strict` | Is there code that is probably a mistake or violates style/layout rules? Includes `KD7019` (redundant scalar `var x: T = 0`/`0.0`/`false`), `KD7020` (`func main()` in `*_test.kd`), and `KD7021` (`verify` block in `*_test.kd`). [Design rules](ARCHITECTURE_INVARIANTS.md) lists the findings. |
| `kuda check` | Does the project compile? It writes no program. |
| `kuda test` | Do the `test` blocks pass? Use `./...` or `dir/...` to discover and test packages recursively. |
| `kuda verify` | Do the `verify` blocks hold? Pass `--strict` (`#712`) to exit `1` on any `UNPROVEN` obligation (including locked `kuda.toml` projects); add `--json` for seal-compatible `"status":"FAIL"`/`"PROVED"` JSON. [Verification](VERIFICATION.md) explains them. |
| `kuda build --facts` | It writes the program, and `app.facts.json` with the cost of each function (`--facts` disables parallel MIR and the `.kfc` cache; normal `kuda build` uses `--jobs=<N>` parallel MIR + 4-target `.kfc` cache from Linux hosts, and `kuda daemon start` + `--daemon` on Linux). |

`check`, `lint` and `verify` take `--json` and then print one JSON object. `kuda fmt` takes one file, the others also a folder.

To run fewer tests while you work:

- `kuda test cart.kd` runs the tests in one file of the package.
- `kuda test ./...` (or `dir/...`) discovers packages recursively across subdirectories and workspace members.
- `kuda test --fn Add .` runs the tests that reach the function `Add`.
- `kuda test --changed .` runs the tests whose code, `@mdpp_file` pages, or `--embed` assets changed since they last passed. It keeps its record in `.kuda/`; do not commit that folder.
- `kuda test --embed name=path .` embeds a named file for `@embed_bytes("name")` and `@embed_str("name")` (repeatable up to 256 assets / 16 MiB total; paths are relative to the working directory; works with `--cell`, `./...`, multi-package runs, and `--json`; rejected with `--list` and `--emit-harness`).

## Set up an editor

`kuda lsp` is a language server. It reports errors while you type, shows a type or a signature on hover, lists the declarations of a file, formats a document, and shows above each function what it costs:

```text
code 107 B · frame 64 B · 3 calls · no allocation · write
```

It also completes names, goes to a definition, finds references, and renames a declaration in all files of its package. For exported (capitalized) package-level symbols inside a `kuda.toml` module workspace, `references` and `rename` also scan sibling packages (including qualified `pkg.Sym`, aliased `alias.Sym`, and selective `import mod.pkg.{Sym}` imports, as well as `*_test.kd` files), failing closed if a sibling file is unreadable, a symlink, collides/shadows, or a `.kdm` document mentions the symbol. Where it is not sure what a name means, it gives no answer, and it refuses a rename that could miss a use. [The compiler manual](../kudac/standalone/README.md#names) lists what is refused.

| Editor | How |
| --- | --- |
| VS Code | Follow [the extension's README](../editors/vscode/README.md). |
| Neovim 0.10 or later | Copy `editors/neovim/kuda.lua` to `~/.config/nvim/plugin/kuda.lua`. |
| Helix | Add `editors/helix/languages.toml` to your own `languages.toml`. |
| Zed | Install the folder `editors/zed` as a development extension. |

Each of them starts `kuda` from your `PATH`. In Neovim, the commands `:KudaAcid` and `:KudaProbe` do not work with this server; they were written for an earlier one.

## Connect an agent

`kuda mcp` is a Model Context Protocol server on standard input and output. It opens no files and no network connections. Each tool takes the text of a program, up to 262,144 bytes, and returns JSON.

| Tool | Result |
| --- | --- |
| `kuda_check` | Errors, with code, position and line |
| `kuda_lint` | Lint findings |
| `kuda_fmt` | The formatted text |
| `kuda_verify` | The result of the contract checks, including `contracts` (`div_non_zero`, `slice_bounds`); omits top-level `"status"` and returns `ok: true` / `isError: false` even on `UNPROVEN` findings (use `kuda verify --strict --json` for strict verdicts, `#712`) |
| `kuda_symbols` | The declarations |
| `kuda_api` | Short help on a topic, such as `syntax` or `capabilities` |
| `kuda_font_lint`, `kuda_font_specimen` | Checks a font source, and draws a sample of it |

Most agents take a command to start. Use `kuda` with the argument `mcp`. The server speaks protocol version `2024-11-05` and has no resources and no prompts. Because a tool sees one text, it does not know the other files of a package: let the agent run `kuda check .` for the full result.

## Look something up

| You want to know | Command |
| --- | --- |
| What an error code means | `kuda explain-error KD4201` |
| How to write idiomatic code | `kuda idioms` (`--json`, optional section) |
| What the project-level style guide requires | `kuda style` (`--json`, optional section) |
| What the reference says about a word | `kuda api arena` |
| What a file offers to others | `kuda doc main.kd` |
| How structs lie in memory, and which permissions a file or a package declares | `kuda explain main.kd`, `kuda explain .` |
| What each function costs | `kuda facts main.kd` |
| Which version, cache and Git this machine has | `kuda doctor` |

Two commands write HTML for a page of your own: `kuda highlight main.kd` prints code with colours, and `kuda md render - < notes.md` turns Markdown into HTML. [The compiler manual](../kudac/standalone/README.md#print-code-as-html) lists the classes and limits.

## Merge by declaration

Git merges lines. Kuda can merge functions, types and constants, so two people who add different functions at the same place get no conflict.

1. Tell Git to use the driver for `.kd` files. Add this line to the file `.gitattributes` of your repository:

   ```text
   *.kd merge=kuda
   ```

2. Register the driver, once for each checkout:

   ```sh
   git config merge.kuda.driver 'kuda merge-driver %O %A %B %P'
   ```

You can also merge three files by hand. Here one side changed `Name` and the other added `Volume`:

```sh
kuda merge --base base.kd --check -o result.kd ours.kd theirs.kd
```

The merge keeps the text of the file. Declarations stay in their order, a group such as `const (...)` stays a group, and every comment and empty line stays at its place. If only one side changed the file, the result is that side, byte for byte.

| Status | What it means |
| --- | --- |
| 0 | The merge is clean |
| 1 | There is a conflict. The text marks it with `<<<<<<<` and `>>>>>>>`, as Git does it, and there is one line about each conflict on standard error |
| 2 | An error: a file that cannot be read, a syntax error, a limit, or a merged text that `--check` refuses. The result is not written |

These changes are conflicts:

- Both sides changed the same part of one declaration: its comment, its attributes, its header or its body. The merge does not join two changes inside one function body, also when they are on different lines.
- One side deleted a declaration and the other changed it.
- Both sides changed the fields of one `@wire struct`.
- A side gives a function more permissions than it had.

**A merge never gives a function more permissions in silence.** If a side adds or widens a `uses` row, or adds a function with one, you get a conflict. The message names the function, what it gains and the side:

```text
kuda: demo::fn::Load gains /fs:rw, /net:ctl in theirs
```

`kuda merge --allow-cap-widening` accepts the change; the Git driver has no such option. `--json` prints the same as `gained_by_ours` and `gained_by_theirs`.

`--check` checks the merged text before it is written, together with the other files of its package. That is the package around the file of `-o`, or around `ours.kd` if there is no `-o` or no other file of the package beside it. If the check fails, nothing is written, and the message names the files that were read. An error in one of these other files also stops the merge, as it stops `kuda check` on the folder. A file is checked alone if its folder has no other file of the package or holds more than one program; the message says so.

A new result file gets the mode that your umask allows. A file that is there already keeps its mode.

A file can have 1,048,576 bytes. A larger one is refused with its size and the limit. For `kuda entity`, the file in the standard format can have 524,288 bytes.

`kuda entity diff old.kd new.kd` shows what changed between two versions by declaration, also when the file was reordered:

```text
signature_changed demo::fn::Load
capability_widened demo::fn::Load /fs:rw, /net:ctl
```

A `capability_widened` line names the entries that the declaration gains, and an `added` line the entries of the new declaration. For a method of an `impl` block or a trait it adds the method, as in `/proc:exec in Save`. With `--json` they are the list `gained`.

`kuda entity list` prints each declaration with a SHA-256 of its signature and one of its body. Both take `--json`.

For targeted edits, `kuda entity` also supports declaration-level queries and atomic mutations:

- `kuda entity get [--json] <file.kd|-> <id>` — prints the formatted declaration source (or JSON with `id`, `kind`, `sig_digest`, `body_digest`, `caps`, and `source`); exits `1` if `<id>` is absent.
- `kuda entity replace [--in-place|-i] [-o <out.kd>] [--json] [--expect-digest <hex>] [--allow-cap-widening] <file.kd|-> <id> <replacement.kd|->` — replaces exactly one declaration matching `<id>` (auto-prepending the target's `pkg` clause if omitted), enforces optional 16- or 64-hex `body_digest` CAS, refuses explicit `uses` widening as well as newly introduced direct built-in or intra-file transitive effects unless `--allow-cap-widening` (use `kuda check` for cross-file package capability checks), formats and re-parses fail-closed, and writes atomically (refusing symlinks, non-regular targets, and output aliases of the input files).
- `kuda entity insert [--in-place|-i] [-o <out.kd>] [--json] [--after <id>|--before <id>] <file.kd|-> <snippet.kd|->` — inserts one new declaration (default: after the last declaration and before trailing comments; refuses duplicate IDs or missing anchors).
- `kuda entity delete [--in-place|-i] [-o <out.kd>] [--json] [--expect-digest <hex>] <file.kd|-> <id>` — removes `<id>` with optional CAS verification and re-parse validation.
- `kuda entity apply [--in-place|-i] [-o <out.kd>] [--json] [--allow-cap-widening] <file.kd|-> <patch.json|->` — applies a strict JSON patch array (`[...]` or `{"ops":[...]}`) of `replace`, `insert`, and `delete` operations atomically in memory before writing any bytes.

Passing `-` reads from standard input (rejecting empty or oversized input). In-place edits (`-i`) serialize cooperating `kuda entity` writers on the same file with a sibling lockfile, perform best-effort target content SHA-256 revalidation before rename (to catch most unlocked external writes), and use Linux `/proc/self/fd` identity checks for atomic replacement (`-i` and `-o` require symlink inspection and `/proc/self/fd` verification).

## Record a run and repeat it

A program built with `--tape` can write everything it reads to a file, and later run again from that file. The second run prints the same text and ends with the same status, without the input, the network or the clock.

```sh
kuda build --tape -o count examples/wc_script.kd
KUDA_RECORD=run.tape ./count notes.txt
KUDA_REPLAY=run.tape ./count
```

`kuda tape list run.tape` prints the events, and `kuda tape diff` compares two tapes. **A tape holds all input, and the value of each environment variable that the program names, so it can hold passwords.** Look at it before you share it. The compiler manual shows how to [choose the variables on a tape](../kudac/standalone/README.md#choose-the-variables-on-a-tape), and how to [stop a replay at a line](../kudac/standalone/README.md#look-inside-a-replay) and look at the values.

## Know what you ship

- **Same input, same program, fast rebuilds.** Two builds of the same source with the same compiler give the same bytes. `kuda build` caches compiled outputs under `CacheDomain = "kuda-build-cache-v4"` (`kudac/standalone/cache.kd`), normalizing comments and whitespace while preserving line structure (up to 256 MiB / 512 programs; pass `--no-cache` to bypass). The compiler itself is checked byte-for-byte; see [How the compiler builds itself](SELF_HOSTING.md).
- **Signed seals and bound facts.** `kuda build --seal=strict --facts --proof=app.verify.json --sign-key=release.key` embeds an ML-DSA-65 signed `.kuda.seal` receipt bound to `<program>.facts.json` and `<program>.proof.json` (4-file atomic staging), and the kernel enforces the sealed capabilities. See [The sandbox](CELLS_RUNTIME.md) and [Verification](VERIFICATION.md#signed-builds-facts-proofs-and-receipts).
- **Locked sources.** If the project has a `kuda.lock`, `check` and `build` stop with `KD5010` when a source file changed, `.kd` or `.kdm`. `kuda lock .` writes the file, `kuda lock --verify .` compares it with the sources, and `kuda audit .` also reports dependencies that need more than the manifest allows. The compiler manual shows [how to work with a lockfile](../kudac/standalone/README.md#write-and-check-a-lockfile).

## Inspect a program

Run these commands with the standalone compiler. Each accepts `--json` unless noted.

| Command | What it checks |
| --- | --- |
| `kuda acid main.kd:12` | The function at line 12, its callers before inlining, and its permissions |
| `kuda explain --caps main.kd` | Functions and the capabilities they use |
| `kuda fix main.kd` | Proposed missing `uses` row for `main` plus conservative `KD7015` (compound ops) and `KD7019` (redundant scalar zero-init) auto-remediation |
| `kuda daemon start\|stop\|status` | Manages the Linux warm CoW fork server (`AF_UNIX` `KDD1`, `SO_PEERCRED`, `2.4×–2.7×` faster warm cached builds with `--daemon` or `KUDA_DAEMON=1`; `#720`, `#725`; no `--json` flag) |
| `kuda pprof top -n 10 app.prof` | The ten most expensive CPU functions or WebGPU passes. Add `--cum` for inclusive time or `--focus NAME` to select stacks with an exact frame name. See [profiling](PROFILING.md). |
| `kuda verify-receipt app` | Whether a Linux ELF binary and its embedded `.kuda.seal` receipt agree |
| `kuda verify-receipt --require-signed --pubkey "$PUBKEY" --require-facts app` | Whether the ML-DSA-65 signature matches a pinned trusted key and `app.facts.json` (regular file verified by `/proc/self/fd/<fd>` `(dev, ino)` identity, 16 MiB limit) matches the embedded digest. Also supports `--require-ct` and `--require-rt`. See [the manual](../kudac/standalone/README.md#sign-and-verify-a-sealed-program). |

Read the change from `kuda fix` before applying it with `kuda fix --write main.kd`. The tool checks built-in operations reachable from `main`, proposes conservative `KD7015` (`x = x <op> y` for `+`, `-`, `*`, `&`, `|`, `^` on simple identical identifier targets with single-operand precedence-safe RHS expressions, skipping multi-term expressions like `x = x * a + b`) and `KD7019` (redundant scalar zero initializers `var x: T = 0`/`0.0`/`false` with an explicit primitive scalar type annotation) rewrites while preserving comments, formatting, and idempotency, and runs `kuda check --no-cache` on the proposed edit. It refuses to broaden an existing path grant. It replaces a regular file atomically, retains its basic permissions, and refuses symbolic links.

To collect a profile on Linux/amd64, build with `kuda build --pprof -o app main.kd` and start the program with `./app --cpuprofile=app.prof`.

## Interpret a function

```sh
kuda miri main.kd
kuda miri --fn answer --max-steps=200000 --json calc.kd
```

The interpreter runs the compiler's intermediate instructions. It checks memory accesses, division and explicit traps. The default budget is 100,000 steps. Select a function without parameters to see its result. The JSON report omits program output.

| Status | Meaning |
| --- | --- |
| 0 | The run succeeded |
| 1 | A runtime check failed (`KD8001`) or the program exited unsuccessfully (`KD8008`) |
| 2 | Invalid arguments, an unsupported operation or an interpreter limit (`KD8007`) |

The interpreter reads the same initial bytes as native code for numeric arrays, including nested arrays. A package record or payload enum with an initializer needs native startup code. Reading one in the interpreter reports `KD8007`. Some system calls, callable initializers, arrays of text and aggregate results also require a native run.

## Repeat a simulation on Linux

```sh
kuda sim --seed=10 --runs=6 --timeout=30000 --json main.kd
```

Kuda builds the program once with `--tape`. It runs seeds 10 through 15 twice each and compares stdout and exit status. The first failure stops the run. `--no-determinism` skips the second executions. The default is ten seeds starting at 1. Each execution has a 30,000 ms wall-clock deadline and a 256 KiB stdout limit. `--timeout=0` removes the deadline.

To replay a failing seed, build with `kuda build --tape -o app main.kd` and set these variables when starting the executable.

| Variable | CLI option | Meaning |
| --- | --- | --- |
| `KUDA_SIM_SEED` | `--seed` | Unsigned seed for random bytes and fault injection |
| `KUDA_SIM_TIME` | `--time` | Initial time in nanoseconds, default 1700000000000000000 |
| `KUDA_SIM_FAULT_RATE` | `--fault-rate` | Faults per thousand eligible I/O operations, default 0 |

Clock reads, sleeps and finite poll timeouts use virtual time. File and network operations still reach the host. Use disposable data. Simulation requires a seed and cannot run with `KUDA_RECORD` or `KUDA_REPLAY`.

## Sign a module

Keep the key and output archive outside the folder you pack.

```sh
kuda mod keygen --out author.key
kuda mod pack --key author.key --out example.kdmod ./example
kuda mod verify --pubkey "$PUBLISHER_KEY" example.kdmod
```

Give the verifier the hexadecimal public key you trust for the publisher. Obtain it independently of the archive. The command checks the public key, signature, file hashes, paths and policy. A match identifies the signer and the bytes. It cannot establish that running the code is safe.

The key file contains `algorithm`, `seed` and `pubkey` lines. Keep the seed private. Key generation refuses to replace a file. Without `--out`, it prints the seed. Packing lists included files, skips hidden entries and the top-level `dist` folder, and refuses links and private key material. A bare line of 64 hexadecimal digits can be a private seed and is rejected too.

A `KUDA-MOD-V1` archive has a signed metadata header, the ML-DSA-65 public key and signature, and sorted entries with path and content lengths, SHA-256 digest, relative path and bytes. The header includes a SHA-256 Merkle root. The limits are 256 files, 1 MiB per file, 4 MiB per archive and 64 distinct capabilities.

Verification rejects build scripts, ambient initialization and declared `/unsafe` capabilities. `--allow-unsafe` permits that last category. `--pure` requires an additional conservative source check. The compiler lexer rejects imports, declared capabilities and potential calls, including calls in functions without a `uses` row. It can also reject parentheses in otherwise pure expressions. All three commands accept `--json`.

## Earlier commands

Retired Stage-0 Go commands (`bootstrap`, `emit-c23-parser`, `eval`, `k8s`, `resume`, `task`, and SLSA/CycloneDX emission) are preserved only at Git tag `bootstrap-go-archive`.
