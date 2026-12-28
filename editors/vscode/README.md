# Kuda for VS Code

Open a `.kd` or `.kdm` file to start `kuda lsp`. The extension uses VS Code and Node built-ins. It needs no npm install, build step, or `node_modules` directory.

## Install from the repository

1. Run `go install ./cmd/kuda` at the repository root. Put the Go binary directory on your PATH or set `kuda.lsp.command` to the executable path in VS Code user settings.
2. Copy `editors/vscode` into your VS Code extensions directory, or run the following command from the repository root on macOS or Linux.

   ```sh
   ln -s "$PWD/editors/vscode" "$HOME/.vscode/extensions/odvcencio.kuda-lang-0.1.0"
   ```

3. Reload the VS Code window and open a Kuda project. Run **Kuda: Probe Language Server** to see the capability report in the Kuda output channel. The equivalent terminal command is `kuda lsp --probe --client vscode --json`.

Try hovering over `ClampI64` in a Kuda file.

```kuda
pkg demo

import std.core

func percent(value: i64) -> i64 {
    return core.ClampI64(value, 0, 100)
}
```

## Editor features

- Read diagnostics, hover documentation, completions, signature help, and inlay hints. **Kuda: Inspect Declaration** shows details for the declaration at the cursor.
- Jump to definitions, type definitions, implementations, and references. Browse document and workspace symbols, call and type hierarchies, document links, and matching highlights.
- Preview renames, apply quick fixes and refactorings, format documents, fold regions, and expand selections. Semantic highlighting supports full and incremental updates.

CodeLens shows commands above tests, simulations, verification blocks, and benchmarks. To run a command, trust the project in VS Code, set `kuda.workspace.trusted` to `true` for that workspace, and reload the window. The setting defaults to `false`. Click a label or use the command palette to choose a target. Benchmarks currently report that execution is unsupported. If a snapshot expires, use a refreshed label.

## Use the self-hosted server

The self-hosted `kuda` binary has a smaller server that needs no Go. To use it, build the binary as described in `kudac/standalone/README.md`, set `kuda.lsp.command` to its path, and reload the window.

You get diagnostics, hover, the document outline and formatting. Above each function you see what it costs, for example `code 130 B · frame 32 B · no calls · no allocation · no system calls`. These numbers belong to the last saved version of the package. See "Costs above each function" in `kudac/standalone/README.md`.

The extension leaves out every feature that the server does not announce, such as completion, go to definition and rename. These also need the Go-based server:

- **Kuda: Probe Language Server**, **Kuda: Inspect Declaration** and the test commands.
- Kuda Markup. The self-hosted server reads a `.kdm` file as Kuda source and reports `KD1001`.
- Names from other files. The self-hosted server checks each document alone, so it reports `KD2002` or `KD2005` for a name from a sibling file. Run `kuda check` on the folder for the package result.

The server holds 128 open documents of up to 262,144 bytes each.

## Settings

The server runs in the first workspace folder. The default `kuda.lsp.command` is `kuda` and `kuda.lsp.args` defaults to `["lsp"]`. Reload the window after changing startup or trust settings.

Set `kuda.inlayHints.enable` to `false` to hide all hints. Under `kuda.inlayHints`, toggle `types`, `parameters`, `sizes`, `uses`, and `allocFacts` individually. All five default to enabled.
