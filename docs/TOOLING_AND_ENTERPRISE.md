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
| `kuda lint` | Is there code that is probably a mistake? [Design rules](ARCHITECTURE_INVARIANTS.md) lists the findings. |
| `kuda check` | Does the project compile? It writes no program. |
| `kuda test` | Do the `test` blocks pass? |
| `kuda verify` | Do the `verify` blocks hold? [Verification](VERIFICATION.md) explains them. |
| `kuda build --facts` | It writes the program, and `app.facts.json` with the cost of each function |

`check`, `lint` and `verify` take `--json` and then print one JSON object. `kuda fmt` takes one file, the others also a folder.

To run fewer tests while you work:

- `kuda test cart.kd` runs the tests in one file of the package.
- `kuda test --fn Add .` runs the tests that reach the function `Add`.
- `kuda test --changed .` runs the tests whose code changed since they last passed. It keeps its record in `.kuda/`; do not commit that folder.

## Set up an editor

`kuda lsp` is a language server. It reports errors while you type, shows a type or a signature on hover, lists the declarations of a file, formats a document, and shows above each function what it costs:

```text
code 107 B · frame 64 B · 3 calls · no allocation · write
```

It also completes names, goes to a definition, finds references, and renames a declaration in all files of its package. Where it is not sure what a name means, it gives no answer, and it refuses a rename that could miss a use. [The compiler manual](../kudac/standalone/README.md#names) lists what is refused.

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
| `kuda_verify` | The result of the contract checks |
| `kuda_symbols` | The declarations |
| `kuda_api` | Short help on a topic, such as `syntax` or `capabilities` |
| `kuda_font_lint`, `kuda_font_specimen` | Checks a font source, and draws a sample of it |

Most agents take a command to start. Use `kuda` with the argument `mcp`. The server speaks protocol version `2024-11-05` and has no resources and no prompts. Because a tool sees one text, it does not know the other files of a package: let the agent run `kuda check .` for the full result.

## Look something up

| You want to know | Command |
| --- | --- |
| What an error code means | `kuda explain-error KD4201` |
| How to write idiomatic code | `kuda idioms` |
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

## Record a run and repeat it

A program built with `--tape` can write everything it reads to a file, and later run again from that file. The second run prints the same text and ends with the same status, without the input, the network or the clock.

```sh
kuda build --tape -o count examples/wc_script.kd
KUDA_RECORD=run.tape ./count notes.txt
KUDA_REPLAY=run.tape ./count
```

`kuda tape list run.tape` prints the events, and `kuda tape diff` compares two tapes. **A tape holds all input, and the value of each environment variable that the program names, so it can hold passwords.** Look at it before you share it. The compiler manual shows how to [choose the variables on a tape](../kudac/standalone/README.md#choose-the-variables-on-a-tape), and how to [stop a replay at a line](../kudac/standalone/README.md#look-inside-a-replay) and look at the values.

## Know what you ship

- **Same input, same program.** Two builds of the same source with the same compiler give the same bytes. The compiler itself is checked this way, see [How the compiler builds itself](SELF_HOSTING.md).
- **A list of permissions.** `kuda build --seal` writes `<program>.seal.json` with the capabilities and system calls of the program, and the kernel enforces them. See [The sandbox](CELLS_RUNTIME.md).
- **Locked sources.** If the project has a `kuda.lock`, `check` and `build` stop with `KD5010` when a source file changed, `.kd` or `.kdm`. `kuda lock .` writes the file, `kuda lock --verify .` compares it with the sources, and `kuda audit .` also reports dependencies that need more than the manifest allows. The compiler manual shows [how to work with a lockfile](../kudac/standalone/README.md#write-and-check-a-lockfile).

## What is gone

The Go-based compiler had more commands: `fix`, `miri`, `mod` and `verify-receipt`, and eight others such as `eval`, `k8s` and `pprof`. It also wrote build receipts in the SLSA and CycloneDX formats. Today's compiler has none of these. When you type one of the first four, `kuda` names the last release that has it. The others are unknown commands. In both cases the status is 2. The source of that compiler is at the Git tag `bootstrap-go-archive`.
