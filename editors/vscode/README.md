# Kuda for VS Code

This extension colours `.kd` files and connects VS Code to `kuda lsp`, the editor server inside the compiler. It has no build step and no npm packages.

## Install

1. Install `kuda` and put it on your `PATH`. The [main README](../../README.md) says how.
2. Link the extension into your VS Code folder. On Linux or macOS, run this in the top folder of a checkout:

   ```sh
   ln -s "$PWD/editors/vscode" "$HOME/.vscode/extensions/odvcencio.kuda-lang-0.1.0"
   ```

   On Windows, copy `editors/vscode` into the extensions folder of VS Code. The extension needs a `kuda` that it can start. The release archives are for Linux; [the compiler manual](../../kudac/standalone/README.md#run-the-compiler-on-windows) says how to build a `kuda.exe`.

3. Reload the VS Code window and open the folder of a Kuda project.

To try it, open this file and add the line `let limit: str = 100` to the function. The editor marks the `100` with `KD2015`, a type mismatch.

```kuda
pkg demo

import std.core

func percent(value: i64) -> i64 {
    return core.ClampI64(value, 0, 100)
}
```

## What you get

- **Errors** while you type. The server checks a file together with the saved files of its package.
- **Hover**: the type of a local or a field, or the signature of a function and its comment.
- **Go to Definition** and **Find All References**, in all files of the package.
- **Rename Symbol**. It changes all files of the package, or it says why it cannot.
- **Completion**: the fields and methods after `value.`, the variants after `Type.`, and the names in scope.
- **Outline** of the file.
- **Format Document**, with the same result as `kuda fmt`.
- **Costs above each function**, for example `code 107 B · frame 64 B · 3 calls · no allocation · write`. The numbers belong to the last saved version of the package.

A misuse of an imported package can still pass here, and lint findings are not shown. Run `kuda check .` in the folder for the full result, and `kuda lint` on a file.

## What does not work

The extension was written for an earlier server, part of the retired Go-based compiler, that did more. With today's server:

- These commands in the palette fail: **Kuda: Probe Language Server**, **Kuda: Inspect Declaration**, **Kuda: Run Test**, **Kuda: Run Simulation**, **Kuda: Verify**, **Kuda: Run Benchmark** and **Kuda: Profile Benchmark CPU**.
- The settings under `kuda.inlayHints` and `kuda.workspace.trusted` have no effect.
- A `.kdm` file is coloured, but the server reads it as Kuda source and reports `KD1001`.

## Settings

| Setting | Default | Meaning |
| --- | --- | --- |
| `kuda.lsp.command` | `kuda` | The path of the compiler |
| `kuda.lsp.args` | `["lsp"]` | Its arguments |

Reload the window after you change one. The server runs in the first folder of the workspace. It holds 128 open documents of up to 262,144 bytes each.

The [compiler manual](../../kudac/standalone/README.md) lists what the server supports and its limits. For Neovim, Zed and Helix, see the files in `editors/`.
