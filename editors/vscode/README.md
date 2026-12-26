# Kuda VS Code Extension

Provides `.kd` syntax highlighting, language configuration, and configuration settings for the built-in Kuda LSP 3.17 server (`kuda lsp`).

## Local Setup

1. Ensure the `kuda` binary is on your `PATH`:
   ```sh
   go install ./cmd/kuda
   ```
2. Symlink or copy this directory into your VS Code extensions folder:
   ```sh
   ln -s "$PWD" "$HOME/.vscode/extensions/odvcencio.kuda-lang-0.1.0"
   ```
3. Restart VS Code or run **Developer: Reload Window**. Any LSP client pointed at `kuda lsp` automatically activates:
   - Incremental UTF-16 sync & `publishDiagnostics` with `docs/SPEC.md#KDxxxx` links
   - Hover (`@wire` layout, Plan 9 `uses`, `@derive` helpers, doc comments)
   - Context-aware completion (`.`, `:`, `@`, `/`, `std::*`)
   - Cross-file go-to-definition, references, prepareRename, rename, and `workspace/symbol`
   - Semantic tokens (`grammar/highlights.scm`), inlay hints, signature help, formatting, and quick-fix code actions
   - Custom `acid/inspect` introspection endpoint
